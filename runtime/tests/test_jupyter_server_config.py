"""Unit tests for runtime/jupyter_server_config.py security and config guardrails."""

import os
import types
import unittest
from pathlib import Path

CONFIG_PATH = Path(__file__).resolve().parent.parent / "jupyter_server_config.py"
VALID_TOKEN = "a1b2c3d4e5f60718" * 4  # 64 hex chars (256-bit)


def load_config(env: dict[str, str]):
    """Load jupyter_server_config.py in isolation with a mocked get_config()."""
    saved_env = os.environ.copy()
    os.environ.clear()
    os.environ.update(env)
    cfg = types.SimpleNamespace(
        ServerApp=types.SimpleNamespace(),
        IdentityProvider=types.SimpleNamespace(),
        PasswordIdentityProvider=types.SimpleNamespace(),
        FileContentsManager=types.SimpleNamespace(),
    )
    namespace = {"get_config": lambda: cfg}
    try:
        source = CONFIG_PATH.read_text(encoding="utf-8")
        exec(compile(source, str(CONFIG_PATH), "exec"), namespace)
        return cfg
    finally:
        os.environ.clear()
        os.environ.update(saved_env)


class TestJupyterServerConfig(unittest.TestCase):
    def test_valid_defaults(self):
        cfg = load_config({"JUPYTER_TOKEN": VALID_TOKEN})
        self.assertEqual(cfg.ServerApp.ip, "0.0.0.0")
        self.assertEqual(cfg.ServerApp.port, 8888)
        self.assertEqual(cfg.ServerApp.port_retries, 0)
        self.assertFalse(cfg.ServerApp.open_browser)
        self.assertTrue(cfg.ServerApp.allow_remote_access)
        self.assertTrue(cfg.ServerApp.trust_xheaders)
        self.assertEqual(cfg.ServerApp.root_dir, "/workspace")
        self.assertEqual(cfg.ServerApp.preferred_dir, "/workspace")
        self.assertFalse(cfg.ServerApp.allow_root)
        self.assertEqual(cfg.IdentityProvider.token, VALID_TOKEN)
        self.assertFalse(cfg.ServerApp.allow_unauthenticated_access)
        self.assertEqual(cfg.PasswordIdentityProvider.hashed_password, "")
        self.assertFalse(cfg.ServerApp.disable_check_xsrf)
        self.assertFalse(cfg.FileContentsManager.delete_to_trash)
        self.assertFalse(cfg.ServerApp.terminals_enabled)
        self.assertEqual(cfg.ServerApp.log_level, "INFO")

    def test_terminals_opt_in_override(self):
        cfg = load_config({"JUPYTER_TOKEN": VALID_TOKEN, "GPUBUDDY_ENABLE_TERMINALS": "1"})
        self.assertTrue(cfg.ServerApp.terminals_enabled)

    def test_token_minimum_length_boundary(self):
        # 31 chars must fail; 32 chars must succeed
        short_tok = "x" * 31
        with self.assertRaises(RuntimeError) as ctx:
            load_config({"JUPYTER_TOKEN": short_tok})
        self.assertNotIn(short_tok, str(ctx.exception))

        exact_tok = "x" * 32
        cfg = load_config({"JUPYTER_TOKEN": exact_tok})
        self.assertEqual(cfg.IdentityProvider.token, exact_tok)

    def test_invalid_tokens_rejected_without_leaking(self):
        bad_tokens = [
            "",
            "   ",
            "short",
            "a" * 20 + " " + "b" * 20,
            "a" * 20 + "\t" + "b" * 20,
            "a" * 20 + "\n" + "b" * 20,
            "a" * 20 + "\r" + "b" * 20,
            "a" * 20 + "\x01" + "b" * 20,
            "a" * 20 + "\x1f" + "b" * 20,
            "a" * 20 + "\x7f" + "b" * 20,
        ]
        with self.assertRaises(RuntimeError):
            load_config({})
        for bad in bad_tokens:
            with self.subTest(token=repr(bad)):
                with self.assertRaises(RuntimeError) as ctx:
                    load_config({"JUPYTER_TOKEN": bad})
                if len(bad.strip()) >= 5:
                    self.assertNotIn(bad, str(ctx.exception))

    def test_port_boundaries(self):
        for valid_port in ("1024", "8888", "65535"):
            with self.subTest(port=valid_port):
                cfg = load_config({"JUPYTER_TOKEN": VALID_TOKEN, "JUPYTER_PORT": valid_port})
                self.assertEqual(cfg.ServerApp.port, int(valid_port))

        for bad_port in ("", "abc", "0", "-1", "80", "1023", "65536", "999999", "88.88"):
            with self.subTest(bad_port=bad_port):
                with self.assertRaises(RuntimeError):
                    load_config({"JUPYTER_TOKEN": VALID_TOKEN, "JUPYTER_PORT": bad_port})

    def test_log_level_override(self):
        cfg = load_config({"JUPYTER_TOKEN": VALID_TOKEN, "JUPYTER_LOG_LEVEL": "WARNING"})
        self.assertEqual(cfg.ServerApp.log_level, "WARNING")


if __name__ == "__main__":
    unittest.main(verbosity=2)
