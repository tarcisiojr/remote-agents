"""Roda numa sandbox enquanto o proxy de saída é trocado (test-upgrade.py) e anota, uma linha
JSON por vez, o que ele responde. Argumentos: o destino permitido, o proibido e os de uma
conexão longa cada. Para quando a pasta do registro ganha o arquivo "parar" e, com todas as
respostas anotadas, cria o "acabou"."""
import json
import pathlib
import socket
import ssl
import sys
import threading
import time

PROXY = ("egress.ra-control.svc", 3128)
HERE = pathlib.Path(__file__).parent
STOP = HERE / "parar"
TLS = ssl._create_unverified_context()  # interessa o proxy, e não o certificado do destino
lock = threading.Lock()


def note(what, got, started=None):
    now = time.time()
    line = {"at": round(now, 1), "what": what, "got": got, "took": round(now - (started or now), 1)}
    with lock, open(HERE / "registro", "a") as out:
        out.write(json.dumps(line) + "\n")


def tunnel(host):
    """O código do proxy e, se ele abriu, a conexão com o destino, ainda sem TLS."""
    raw = socket.create_connection(PROXY, timeout=15)
    raw.sendall(f"CONNECT {host}:443 HTTP/1.1\r\nHost: {host}:443\r\n\r\n".encode())
    head = b""
    while b"\r\n\r\n" not in head:
        more = raw.recv(4096)
        if not more:
            raise ConnectionError("o proxy fechou sem responder")
        head += more
    code = head.split()[1].decode()
    if code != "200":
        raw.close()
        return code, None
    return code, raw


def secure(raw, host):
    return TLS.wrap_socket(raw, server_hostname=host)


def ask(conn, host):
    """Um pedido sem corpo na resposta, para a conexão servir ao próximo."""
    conn.sendall(f"HEAD / HTTP/1.1\r\nHost: {host}\r\nUser-Agent: curl/8\r\n\r\n".encode())
    head = b""
    while b"\r\n\r\n" not in head:
        more = conn.recv(4096)
        if not more:
            raise ConnectionError("fechada")
        head += more


def short(what, host):
    started = time.time()
    try:
        code, raw = tunnel(host)
    except OSError as err:
        note(what, f"erro: {err}", started)
        return
    note(what, code, started)
    if raw:
        try:
            secure(raw, host).close()
        except OSError as err:  # o proxy abriu: pode ser só a internet
            note(f"{what}, depois de aberto", f"erro: {err}", started)


def steady(what, host):
    """Uma conexão a cada meio segundo, sem esperar a anterior: uma que demorasse esconderia o
    que acontece às seguintes."""
    asked = []
    while not STOP.exists():
        asked.append(threading.Thread(target=short, args=(what, host)))
        asked[-1].start()
        time.sleep(0.5)
    for one in asked:
        one.join()


def long(host):
    what = f"longa {host}"
    try:
        _, raw = tunnel(host)
        conn = secure(raw, host)
        while not STOP.exists():
            ask(conn, host)
            note(what, "ok")
            time.sleep(2)
        conn.close()
        note(what, "fim")
    except (OSError, AttributeError) as err:  # AttributeError: o proxy não abriu
        note(what, f"erro: {err}")


if __name__ == "__main__":
    allowed, forbidden, *longs = sys.argv[1:]
    work = [(steady, ("permitido", allowed)), (steady, ("proibido", forbidden)), *((long, (h,)) for h in longs)]
    threads = [threading.Thread(target=target, args=args) for target, args in work]
    for one in threads:
        one.start()
    for one in threads:
        one.join()
    (HERE / "acabou").touch()
