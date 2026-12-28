"""A conferência da conta do login no pod da sandbox (ADR 0071), com um login inventado: ligar não
cria nenhum pod auxiliar, a troca de conta não liga o agente, e as contas não aparecem no cluster."""
import json
import subprocess
import time

from kube import call, fail, in_state, kubectl, sandbox, wait

A, B = ("aaaaaaaa-0000-4000-8000-000000000001", "bbbbbbbb-0000-4000-8000-000000000002")


def _write(sid, account):
    login = {"claudeAiOauth": {"accessToken": "inventado", "refreshToken": "inventado", "organizationUuid": account}}
    script = "umask 077; mkdir -p $HOME/.agent-login/claude; cat > $HOME/.agent-login/claude/.credentials.json"
    out = kubectl("-n", "ra-exec", "exec", "-i", f"ra-{sid}-0", "-c", "agentd", "--", "sh", "-c", script, stdin=json.dumps(login))
    if out.returncode:
        fail(f"escrevendo o login inventado: {out.stderr}")


def _state():
    return next(x for x in call("GET", "/api/v1/agent-logins")["items"] if x["agent"] == "claude")


def _refused(sid, state):
    def done():
        s = sandbox(sid)
        if s["state"] == "running":
            fail(f"a sandbox ligou com o login de outra conta: {s}")
        return s["state"] == state and "mudou de conta" in (s.get("lastError") or "") and s
    wait(f"recusada, e fica {state}", done)
    pods = kubectl("-n", "ra-exec", "get", "pods", "-l", f"remote-agents.sandbox={sid}", "-o", "name").stdout
    assert not pods, f"o pod recusado deveria sair: {pods}"


def _set(sid):
    found = json.loads(kubectl("-n", "ra-exec", "get", "statefulset", f"ra-{sid}", "-o", "json").stdout)
    return found["metadata"]["uid"], found["spec"]["replicas"]


def _timed(what, action, sid=None):
    started = time.time()
    done = action()
    sid = sid or done["id"]
    wait(what, lambda: in_state(sid, "running"))
    print(f"ok: {what}: {time.time() - started:.1f}s até running", flush=True)
    return sid


def _create():
    return call("POST", "/api/v1/sandboxes", {"blueprint": "linux-claude"})


def _resume(sid):
    return lambda: call("POST", f"/api/v1/sandboxes/{sid}/resume", {})


def _suspend(sid):
    call("POST", f"/api/v1/sandboxes/{sid}/suspend", {})
    wait("suspensa", lambda: in_state(sid, "suspended"))


def check():
    """Usa e apaga sandboxes da pessoa que entrou. No fim, o login inventado é apagado."""
    watch = subprocess.Popen(["kubectl", "-n", "ra-exec", "get", "pods", "--watch-only", "-o", "name"], stdout=subprocess.PIPE, text=True)
    seen = None
    try:
        sid = _timed("criar sem login", _create)
        _write(sid, A)
        _suspend(sid)
        _timed("retomar com a primeira conta", _resume(sid), sid)
        assert _state()["state"] == "known" and _state()["account"].startswith(A), _state()

        _write(sid, B)
        _suspend(sid)
        call("POST", f"/api/v1/sandboxes/{sid}/resume", {})
        _refused(sid, "suspended")
        other = _create()["id"]
        _refused(other, "failed")
        born, replicas = _set(other)
        assert replicas == 0, f"a recusada ao criar espera parada: {replicas}"
        assert _state()["state"] == "asked", _state()

        call("POST", "/api/v1/agent-logins/claude/confirm", {"account": _state()["account"]})
        _timed("retomar depois da resposta", _resume(sid), sid)
        _timed("retomar a recusada ao criar", _resume(other), other)
        assert _set(other) == (born, 1), "retomar liga a mesma, sem criar de novo"

        # Nada disto é a mensagem de término, que só quem lê o status do pod vê.
        found = json.loads(kubectl("-n", "ra-exec", "get", "statefulsets,pods,events", "-o", "json").stdout)["items"]
        shown = json.dumps([{k: v for k, v in x.items() if k != "status"} for x in found])
        for pod in (sid, other):
            shown += kubectl("-n", "ra-exec", "logs", f"ra-{pod}-0", "-c", "login").stdout
        assert '"name": "login"' in shown, "a conferência deveria estar no pod da sandbox"
        assert A not in shown and B not in shown, "as contas apareceram no cluster"
        print("ok: as contas não estão na definição, nos eventos nem no log dos pods", flush=True)
    finally:
        watch.terminate()
        seen = set(watch.communicate()[0].split())
    helpers = sorted(p for p in seen if "ra-helper" in p)
    assert not helpers and any(sid in p for p in seen), f"nenhum pod auxiliar ao ligar: {seen}"
    print("ok: nenhum pod auxiliar ao criar nem ao retomar", flush=True)

    call("POST", "/api/v1/agent-logins/claude/erase", {"account": _state()["account"]})
    for each in (sid, other):
        call("DELETE", f"/api/v1/sandboxes/{each}")
    wait("apagadas", lambda: sandbox(sid) is None and sandbox(other) is None)
    left = kubectl("-n", "ra-exec", "get", "secrets", "-o", "name").stdout
    assert sid not in left and other not in left, f"sobrou Secret: {left}"
