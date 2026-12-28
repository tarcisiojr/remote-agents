"""Confere se uma porta desta máquina está livre para um teste: python3 port.py 18080."""
import socket
import sys


def busy(port):
    for host in "127.0.0.1", "::1":
        try:
            socket.create_connection((host, port), timeout=2).close()
            return True
        except OSError:
            pass
    return False


def require_free(port):
    """Os testes criam e apagam coisas: com a porta ocupada, falariam com o que estivesse ali."""
    if busy(port):
        raise SystemExit(f"A porta {port} já está em uso nesta máquina. Encerre quem a ocupa e rode de novo: "
                         f"lsof -nP -iTCP:{port} -sTCP:LISTEN")


if __name__ == "__main__":
    require_free(int(sys.argv[1]))
