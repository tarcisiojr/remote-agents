"""Testes de como os ensaios num cluster escolhem com quem falam. Rode com make chart-test."""
import http.server
import os
import pathlib
import socket
import stat
import subprocess
import tempfile
import threading
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]


class Other(http.server.BaseHTTPRequestHandler):
    """Outro programa, que responderia a tudo como se fosse a plataforma."""
    seen = []

    def do_GET(self):
        self.seen.append(self.path)
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class ForwardTest(unittest.TestCase):
    def setUp(self):
        Other.seen = []
        self.dir = pathlib.Path(self.enterContext(tempfile.TemporaryDirectory()))

    def forward(self, port, kubectl):
        """Roda forward do cluster.sh com um kubectl de mentira."""
        fake = self.dir / "kubectl"
        fake.write_text(f"#!/bin/sh\n{kubectl}\n")
        fake.chmod(fake.stat().st_mode | stat.S_IEXEC)
        script = f"set -eu; KEEP=1; CLUSTER=x; . deploy/k8s/cluster.sh; forward svc/web {port}:80 /healthz; echo seguiu"
        return subprocess.run(["sh", "-c", script], cwd=ROOT, capture_output=True, text=True, timeout=50,
                              env={**os.environ, "PATH": f"{self.dir}:{os.environ['PATH']}"})

    def serve(self):
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Other)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        return server.server_port

    def test_port_in_use(self):
        port = self.serve()
        out = self.forward(port, f"touch {self.dir}/chamado; sleep 30")
        self.assertNotEqual(out.returncode, 0)
        self.assertIn(f"A porta {port} já está em uso", out.stderr)
        self.assertNotIn("seguiu", out.stdout)
        self.assertEqual(Other.seen, [], "nenhum pedido vai para o outro programa")
        self.assertFalse((self.dir / "chamado").exists())

    def test_forward_that_does_not_stay(self):
        out = self.forward(free_port(), "echo 'sem permissão' >&2; exit 1")
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("não ficou de pé", out.stderr)
        self.assertNotIn("seguiu", out.stdout)

    def test_port_taken_after_the_check(self):
        # O outro programa sobe entre a conferência e o kubectl, que só consegue a porta em IPv6.
        port = free_port()
        other = f"python3 -m http.server {port} --bind 127.0.0.1 --directory {self.dir} >/dev/null 2>&1 & other=$!"
        (self.dir / "healthz").touch()
        out = self.forward(port, f"{other}; trap 'kill $other' EXIT TERM; sleep 1; echo 'Forwarding from [::1]:{port} -> 80'; wait")
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("não ficou de pé", out.stderr)

    def test_its_own_forward(self):
        port = free_port()
        (self.dir / "healthz").touch()
        out = self.forward(port, f"echo 'Forwarding from 127.0.0.1:{port} -> 80'; exec python3 -m http.server {port} --bind 127.0.0.1 --directory {self.dir} 2>/dev/null")
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertIn("seguiu", out.stdout)


if __name__ == "__main__":
    unittest.main()
