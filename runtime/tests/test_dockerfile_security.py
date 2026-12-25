"""Static security and hygiene tests for Phase 1 runtime packaging."""

import re
import unittest
from pathlib import Path

RUNTIME_DIR = Path(__file__).resolve().parent.parent
DOCKERFILE = RUNTIME_DIR / "Dockerfile"
DOCKERIGNORE = RUNTIME_DIR / ".dockerignore"
ENTRYPOINT = RUNTIME_DIR / "entrypoint.sh"
CONFIG = RUNTIME_DIR / "jupyter_server_config.py"
SMOKE = RUNTIME_DIR / "smoke_test.sh"


class TestDockerfileSecurity(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.dockerfile = DOCKERFILE.read_text(encoding="utf-8")
        cls.dockerignore = DOCKERIGNORE.read_text(encoding="utf-8")

    def test_base_image_configurable_and_pinned(self):
        self.assertRegex(
            self.dockerfile,
            r"ARG\s+BASE_IMAGE=pytorch/pytorch:\d+\.\d+\.\d+-cuda\d+\.\d+-cudnn\d+-runtime",
        )
        self.assertNotIn(":latest", self.dockerfile)

    def test_no_secret_env_baked_in_image(self):
        # JUPYTER_TOKEN must never appear in an ENV instruction
        self.assertNotRegex(self.dockerfile, r"(?m)^\s*ENV\s+.*JUPYTER_TOKEN")
        # HEALTHCHECK must not reference JUPYTER_TOKEN
        hc_match = re.search(r"(?s)HEALTHCHECK\s+.*?(?:\n\n|\Z)", self.dockerfile)
        self.assertIsNotNone(hc_match)
        self.assertNotIn("JUPYTER_TOKEN", hc_match.group(0))

    def test_non_root_user_enforced(self):
        self.assertRegex(self.dockerfile, r"(?m)^USER\s+\$\{USER_UID\}:\$\{USER_GID\}\s*$")
        self.assertNotIn("allow-root", self.dockerfile)
        self.assertNotIn("allow_root", self.dockerfile)
        self.assertNotRegex(self.dockerfile, r"\bsudo\b")
        self.assertNotIn("openssh-server", self.dockerfile)

    def test_tini_entrypoint_and_minimal_installs(self):
        self.assertIn('ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/entrypoint.sh"]', self.dockerfile)
        self.assertIn("--no-install-recommends", self.dockerfile)
        self.assertIn("rm -rf /var/lib/apt/lists/*", self.dockerfile)
        self.assertIn("pip install --no-cache-dir", self.dockerfile)
        self.assertIn("jupyter-server==${JUPYTER_SERVER_VERSION}", self.dockerfile)
        self.assertIn("ipykernel==${IPYKERNEL_VERSION}", self.dockerfile)

    def test_least_privilege_copy_modes(self):
        self.assertIn("COPY --chmod=0444 jupyter_server_config.py /etc/gpubuddy/jupyter_server_config.py", self.dockerfile)
        self.assertIn("COPY --chmod=0755 entrypoint.sh /usr/local/bin/entrypoint.sh", self.dockerfile)

    def test_dockerignore_allowlist(self):
        lines = [line.strip() for line in self.dockerignore.splitlines() if line.strip() and not line.strip().startswith("#")]
        self.assertEqual(lines[0], "*")
        self.assertIn("!Dockerfile", lines)
        self.assertIn("!entrypoint.sh", lines)
        self.assertIn("!jupyter_server_config.py", lines)

    def test_lf_line_endings_on_all_runtime_files(self):
        for path in (DOCKERFILE, DOCKERIGNORE, ENTRYPOINT, CONFIG, SMOKE):
            with self.subTest(file=path.name):
                self.assertNotIn(b"\r", path.read_bytes(), f"CRLF detected in {path}")


if __name__ == "__main__":
    unittest.main(verbosity=2)
