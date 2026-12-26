#!/usr/bin/env python3
"""Safe, bounded live stress test suite for GPUBuddy Phase 1 container runtime.

Tests:
  1. Security posture inside live hardened container (UID, CapEff, NoNewPrivs, RO config, no docker.sock)
  2. Concurrent HTTP auth load (unauth -> all 403, auth -> all 200, latency stats)
  3. Shared memory (/dev/shm) multi-worker throughput (PyTorch DataLoader pattern)
  4. Cgroup memory limit enforcement (OOM containment)
  5. Crash-safe AUTO_TTL_SECONDS kill under busy CPU loop
  6. Zero JUPYTER_TOKEN leakage in container logs
"""

from __future__ import annotations

import concurrent.futures
import secrets
import statistics
import subprocess
import sys
import time
import urllib.error
import urllib.request

IMAGE = sys.argv[1] if len(sys.argv) > 1 else "gpubuddy-runtime:dev"
HOST_PORT = 18889
PREFIX = "gpubuddy-stress"


def run(cmd: list[str], check: bool = True, timeout: int = 60) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, capture_output=True, text=True, check=check, timeout=timeout)


def cleanup(name: str) -> None:
    subprocess.run(["docker", "rm", "-f", name], capture_output=True, text=True)


def wait_ready(port: int, token: str, timeout_s: int = 30) -> None:
    url = f"http://127.0.0.1:{port}/api/status?token={token}"
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=2) as r:
                if r.status == 200:
                    return
        except Exception:
            time.sleep(0.5)
    raise RuntimeError(f"Server on 127.0.0.1:{port} did not become ready within {timeout_s}s")


def http_status(url: str, timeout: float = 5.0) -> tuple[int, float]:
    t0 = time.perf_counter()
    try:
        with urllib.request.urlopen(url, timeout=timeout) as r:
            r.read()
            return r.status, (time.perf_counter() - t0) * 1000.0
    except urllib.error.HTTPError as e:
        e.read()
        return e.code, (time.perf_counter() - t0) * 1000.0


def test_security_and_http_load() -> None:
    name = f"{PREFIX}-main"
    token = secrets.token_hex(32)
    cleanup(name)
    try:
        run([
            "docker", "run", "-d", "--name", name,
            "--cap-drop=ALL",
            "--security-opt=no-new-privileges",
            "--shm-size=256m",
            "--memory=1g",
            "-p", f"127.0.0.1:{HOST_PORT}:8888",
            "-e", f"JUPYTER_TOKEN={token}",
            "-e", "AUTO_TTL_SECONDS=120",
            "-e", "SESSION_ID=stress-main",
            IMAGE,
        ])
        wait_ready(HOST_PORT, token)

        # 1. Security posture inside container
        probe = run([
            "docker", "exec", name, "python", "-c",
            (
                "import os, pathlib\n"
                "uid = os.getuid()\n"
                "status = dict(l.split(':', 1) for l in pathlib.Path('/proc/self/status').read_text().splitlines() if ':' in l)\n"
                "cap_eff = status.get('CapEff', '').strip()\n"
                "nnp = status.get('NoNewPrivs', '').strip()\n"
                "sock = os.path.exists('/var/run/docker.sock')\n"
                "try:\n"
                "    open('/etc/gpubuddy/jupyter_server_config.py', 'a').close()\n"
                "    cfg_writable = True\n"
                "except PermissionError:\n"
                "    cfg_writable = False\n"
                "print(f'{uid}|{cap_eff}|{nnp}|{sock}|{cfg_writable}')"
            ),
        ]).stdout.strip()
        uid, cap_eff, nnp, sock, cfg_writable = probe.split("|")
        assert int(uid) != 0, f"Expected non-root UID, got {uid}"
        assert cap_eff == "0000000000000000", f"Expected empty CapEff, got {cap_eff}"
        assert nnp == "1", f"Expected NoNewPrivs=1, got {nnp}"
        assert sock == "False", "docker.sock must not exist in container"
        assert cfg_writable == "False", "Security config must not be writable by UID 1000"
        print(f"[PASS] Security posture: uid={uid}, CapEff={cap_eff}, NoNewPrivs={nnp}, docker.sock={sock}, cfg_writable={cfg_writable}")

        # 2. Concurrent HTTP auth flood (100 unauth + 100 auth requests, 25 workers)
        for label, url, expected in [
            ("Unauth flood (100 req, 25 workers)", f"http://127.0.0.1:{HOST_PORT}/api/status", 403),
            ("Auth flood   (100 req, 25 workers)", f"http://127.0.0.1:{HOST_PORT}/api/status?token={token}", 200),
        ]:
            with concurrent.futures.ThreadPoolExecutor(max_workers=25) as ex:
                results = list(ex.map(lambda _: http_status(url), range(100)))
            codes = [c for c, _ in results]
            lats = sorted(ms for _, ms in results)
            bad = [c for c in codes if c != expected]
            assert not bad, f"{label}: unexpected status codes {set(bad)} (expected {expected})"
            p95 = lats[int(0.95 * len(lats)) - 1]
            print(
                f"[PASS] {label}: 100/100 HTTP {expected} "
                f"(min={lats[0]:.1f}ms, avg={statistics.mean(lats):.1f}ms, p95={p95:.1f}ms, max={lats[-1]:.1f}ms)"
            )

        # 3. /dev/shm multi-worker write/read stress (simulates PyTorch DataLoader IPC)
        shm_res = run([
            "docker", "exec", name, "python", "-c",
            (
                "import multiprocessing as mp, os, time\n"
                "def worker(i):\n"
                "    p = f'/dev/shm/gpubuddy_shm_{i}'\n"
                "    data = bytes([i % 256]) * (16 * 1024 * 1024)\n"  # 16 MB each
                "    with open(p, 'wb') as f: f.write(data)\n"
                "    with open(p, 'rb') as f: got = f.read()\n"
                "    os.remove(p)\n"
                "    assert len(got) == len(data)\n"
                "    return len(got)\n"
                "t0 = time.perf_counter()\n"
                "with mp.Pool(4) as pool:\n"
                "    total = sum(pool.map(worker, range(8)))\n"  # 128 MB total round-trip
                "dt = time.perf_counter() - t0\n"
                "print(f'{total // (1024*1024)}MB|{dt:.2f}s')"
            ),
        ]).stdout.strip()
        print(f"[PASS] /dev/shm 4-worker IPC stress: {shm_res} round-trip clean")

        # 4. Token non-leakage in logs
        logs = run(["docker", "logs", name], check=False)
        combined = logs.stdout + logs.stderr
        assert token not in combined, "JUPYTER_TOKEN leaked in container logs!"
        print("[PASS] Token non-leakage verified after 200 HTTP requests")
    finally:
        cleanup(name)


def test_oom_containment() -> None:
    name = f"{PREFIX}-oom"
    cleanup(name)
    try:
        proc = run(
            [
                "docker", "run", "--name", name,
                "--cap-drop=ALL",
                "--security-opt=no-new-privileges",
                "--memory=128m",
                "--memory-swap=128m",
                "--entrypoint", "python",
                IMAGE,
                "-c", "x = bytearray(256 * 1024 * 1024); print(len(x))",
            ],
            check=False,
            timeout=30,
        )
        oom = run(["docker", "inspect", "-f", "{{.State.OOMKilled}} {{.State.ExitCode}}", name]).stdout.strip()
        assert proc.returncode != 0, "Expected OOM allocation to fail inside 128m cgroup"
        print(f"[PASS] Cgroup memory containment: OOMKilled/ExitCode = {oom}")
    finally:
        cleanup(name)


def test_ttl_under_cpu_load() -> None:
    name = f"{PREFIX}-ttl"
    token = secrets.token_hex(32)
    cleanup(name)
    try:
        run([
            "docker", "run", "-d", "--name", name,
            "--cap-drop=ALL",
            "--security-opt=no-new-privileges",
            "--cpus=1",
            "--memory=512m",
            "-e", f"JUPYTER_TOKEN={token}",
            "-e", "AUTO_TTL_SECONDS=6",
            "-e", "SESSION_ID=stress-ttl",
            IMAGE,
        ])
        # Spawn a busy CPU loop inside container simulating a hung kernel
        subprocess.Popen(
            ["docker", "exec", name, "python", "-c", "x=0\nwhile True: x+=1"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        t0 = time.time()
        stopped = False
        while time.time() - t0 < 28:
            state = run(["docker", "inspect", "-f", "{{.State.Running}}", name], check=False).stdout.strip()
            if state == "false":
                stopped = True
                break
            time.sleep(0.5)
        elapsed = time.time() - t0
        assert stopped, "Container did not auto-stop under CPU load!"
        exit_code = run(["docker", "inspect", "-f", "{{.State.ExitCode}}", name]).stdout.strip()
        print(f"[PASS] Crash-safe AUTO_TTL_SECONDS=6 under CPU spin: stopped in {elapsed:.1f}s (exit code {exit_code})")
    finally:
        cleanup(name)


def main() -> None:
    print(f"=== GPUBuddy Environment Stress Tests ({IMAGE}) ===")
    test_security_and_http_load()
    test_oom_containment()
    test_ttl_under_cpu_load()
    print("=== All stress tests passed! ===")


if __name__ == "__main__":
    main()
