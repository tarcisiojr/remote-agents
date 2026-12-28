"""As vagas prontas pela plataforma inteira. `use`, com uma vaga ligada: a sandbox nasce nela, e
outra é reposta. `off`, depois de desligar: não sobra nada, e a sandbox continua."""
import json
import sys

import login_check
from kube import call, fail, in_state, kubectl, login, sandbox, wait


def items(kind, selector=""):
    out = kubectl("-n", "ra-exec", "get", kind, "-o", "json", *(["-l", selector] if selector else []))
    return json.loads(out.stdout)["items"]


def view():
    return call("GET", "/api/v1/ready-slots")


def slot_ids():
    return {p["metadata"]["labels"]["remote-agents.slot"] for p in items("pods", "remote-agents.slot")}


def claims(sid):
    return {c["metadata"]["name"]: c["metadata"]["uid"] for c in items("pvc", f"remote-agents.sandbox={sid}")}


def use():
    wait("vaga pronta", lambda: view() == {"wanted": 1, "ready": 1})
    [slot] = slot_ids()
    disks = claims(slot)
    assert set(disks) == {f"ra-ws-{slot}", f"ra-cfg-{slot}"}, f"os discos da vaga: {disks}"

    sid = call("POST", "/api/v1/sandboxes", {"blueprint": "linux-claude"})["id"]
    assert sid == slot, f"a sandbox deveria ter o id da vaga: {sid} e {slot}"
    wait("sandbox na vaga pronta", lambda: in_state(sid, "running"))
    assert claims(sid) == disks, f"os discos são os da vaga: {claims(sid)} e {disks}"
    wait("vaga solta", lambda: sid not in slot_ids())
    wait("vaga reposta", lambda: view()["ready"] == 1)
    assert slot_ids().isdisjoint({sid}), "a vaga nova tem outro id"
    # A conferência do login é a mesma numa vaga, e a recusa não é uma vaga perdida.
    login_check.check()
    wait("vaga reposta depois", lambda: view()["ready"] == 1)


def off():
    assert view() == {"wanted": 0, "ready": 0}, view()
    [sid] = [s["id"] for s in call("GET", "/api/v1/sandboxes?_limit=200")["results"]]
    wait("nenhuma vaga no cluster", lambda: not slot_ids())
    wait("só os discos da sandbox", lambda: {c["metadata"]["labels"]["remote-agents.sandbox"] for c in items("pvc", "remote-agents.sandbox")} == {sid})
    if "ready-slot" in kubectl("get", "priorityclass", "-o", "name").stdout:
        fail("a PriorityClass das vagas deveria sair com elas")
    wait("a sandbox continua ligada", lambda: in_state(sid, "running"))
    call("DELETE", f"/api/v1/sandboxes/{sid}")
    wait("sandbox apagada com os discos dela", lambda: sandbox(sid) is None and not claims(sid))


login()
{"use": use, "off": off}[sys.argv[1]]()
