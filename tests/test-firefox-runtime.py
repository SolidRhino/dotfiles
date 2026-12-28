#!/usr/bin/env python3
"""Offline regression tests: never start Firefox or touch native preferences."""

import importlib.util
import json
import io
from contextlib import redirect_stderr
import subprocess
from pathlib import Path
import socket
import unittest
from unittest import mock

SPEC = importlib.util.spec_from_file_location("runtime", Path(__file__).with_name("smoke-firefox-runtime.py"))
RUNTIME = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RUNTIME)


def frame(value):
    body = json.dumps(value).encode()
    return str(len(body)).encode() + b":" + body


class MarionetteTest(unittest.TestCase):
    def setUp(self):
        self.client_sock, self.server_sock = socket.socketpair()
        self.addCleanup(self.client_sock.close)
        self.addCleanup(self.server_sock.close)
        self.client_sock.settimeout(1)
        self.server_sock.settimeout(1)
        self.server_sock.sendall(frame({"marionetteProtocol": 3}))
        self.client = RUNTIME.Marionette(self.client_sock)
        self.addCleanup(self.client.close)

    def test_async_result_and_framing(self):
        self.server_sock.sendall(frame([1, 1, None, {"value": {"locale": "nl"}}]))
        params = {"script": "probe", "args": []}
        self.assertEqual(self.client.command("WebDriver:ExecuteAsyncScript", params), {"value": {"locale": "nl"}})
        data = self.server_sock.recv(4096)
        length, body = data.split(b":", 1)
        self.assertEqual(int(length), len(body))
        self.assertEqual(json.loads(body), [0, 1, "WebDriver:ExecuteAsyncScript", params])

    def test_protocol_error(self):
        self.server_sock.sendall(frame([1, 1, {"error": "script timeout"}, None]))
        with self.assertRaisesRegex(RuntimeError, "script timeout"):
            self.client.command("WebDriver:ExecuteAsyncScript", {})

    def test_wrong_response_id(self):
        self.server_sock.sendall(frame([1, 42, None, {}]))
        with self.assertRaisesRegex(RuntimeError, "Unexpected Marionette response"):
            self.client.command("test", {})

    def test_truncated_frame(self):
        self.server_sock.sendall(b"9:{}")
        self.server_sock.shutdown(socket.SHUT_WR)
        with self.assertRaisesRegex(RuntimeError, "Truncated"):
            self.client.receive()


class HostedRunnerGuardTest(unittest.TestCase):
    def test_refuses_local_or_self_hosted_before_native_calls(self):
        for env in ({}, {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "self-hosted"}):
            with self.subTest(env=env), mock.patch.dict(RUNTIME.os.environ, env, clear=True), \
                    mock.patch.object(RUNTIME.sys, "platform", "darwin"), \
                    mock.patch.object(RUNTIME, "defaults") as defaults, \
                    mock.patch.object(RUNTIME.subprocess, "run") as native:
                with self.assertRaisesRegex(RuntimeError, "ephemeral GitHub-hosted"):
                    RUNTIME.main(Path("/nonexistent"))
                defaults.assert_not_called()
                native.assert_not_called()

    def test_refuses_preexisting_domain(self):
        with mock.patch.dict(RUNTIME.os.environ, {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted"}), \
                mock.patch.object(RUNTIME.sys, "platform", "darwin"), \
                mock.patch.object(RUNTIME, "defaults", return_value=mock.Mock(returncode=0)) as defaults, \
                mock.patch.object(RUNTIME.subprocess, "run") as native:
            with self.assertRaisesRegex(RuntimeError, "existing Firefox defaults domain"):
                RUNTIME.main(Path("/nonexistent"))
            self.assertEqual(defaults.call_count, 1)
            native.assert_not_called()


class TemporaryPoliciesTest(unittest.TestCase):
    def setUp(self):
        self.plist = Path("/fixture/policies.plist")
        self.import_error = subprocess.CalledProcessError(1, ["defaults", "import"])
        self.delete_error = subprocess.CalledProcessError(1, ["defaults", "delete"])

    def test_import_failure_without_domain_preserves_error(self):
        with mock.patch.object(RUNTIME, "defaults", side_effect=[
                self.import_error, mock.Mock(returncode=1)]) as defaults:
            with self.assertRaises(subprocess.CalledProcessError) as caught:
                with RUNTIME.temporary_policies(self.plist):
                    self.fail("import failed, probe must not run")
            self.assertIs(caught.exception, self.import_error)
            self.assertEqual([call.args[0] for call in defaults.call_args_list], ["import", "read"])

    def test_partial_import_cleanup_failure_preserves_import_error(self):
        stderr = io.StringIO()
        with mock.patch.object(RUNTIME, "defaults", side_effect=[
                self.import_error, mock.Mock(returncode=0), self.delete_error]) as defaults, redirect_stderr(stderr):
            with self.assertRaises(subprocess.CalledProcessError) as caught:
                with RUNTIME.temporary_policies(self.plist):
                    self.fail("import failed, probe must not run")
            self.assertIs(caught.exception, self.import_error)
            self.assertEqual([call.args[0] for call in defaults.call_args_list], ["import", "read", "delete"])
        self.assertIn("policy cleanup also failed", stderr.getvalue())

    def test_probe_failure_preserved_if_cleanup_fails(self):
        error = RuntimeError("original browser error")
        stderr = io.StringIO()
        with mock.patch.object(RUNTIME, "defaults", side_effect=[
                mock.Mock(returncode=0), self.delete_error]) as defaults, redirect_stderr(stderr):
            with self.assertRaises(RuntimeError) as caught:
                with RUNTIME.temporary_policies(self.plist):
                    raise error
            self.assertIs(caught.exception, error)
            self.assertEqual([call.args[0] for call in defaults.call_args_list], ["import", "delete"])
        self.assertIn("policy cleanup also failed", stderr.getvalue())

    def test_successful_probe_requires_cleanup(self):
        with mock.patch.object(RUNTIME, "defaults", side_effect=[
                mock.Mock(returncode=0), self.delete_error]):
            with self.assertRaises(subprocess.CalledProcessError) as caught:
                with RUNTIME.temporary_policies(self.plist):
                    pass
            self.assertIs(caught.exception, self.delete_error)

    def test_successful_import_and_cleanup(self):
        with mock.patch.object(RUNTIME, "defaults", return_value=mock.Mock(returncode=0)) as defaults:
            with RUNTIME.temporary_policies(self.plist):
                pass
            self.assertEqual([call.args[0] for call in defaults.call_args_list], ["import", "delete"])


if __name__ == "__main__":
    unittest.main()
