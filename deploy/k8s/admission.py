"""O que a política do cluster aceita no pod de uma sandbox (templates/docker.yaml). Parte do pod
que a plataforma criou e pede ao cluster, sem criar nada, variações dele."""
import copy
import json
import re

from kube import fail, kubectl


def _set(where, **values):
    def change(pod):
        target = pod["spec"]["initContainers"][0]
        for key in where:
            target = target.setdefault(key, {})
        target.update(values)
    return change


def _labels(**labels):
    def change(pod):
        pod["metadata"]["labels"] = labels
    return change


def _second(pod):
    pod["spec"]["initContainers"].append(pod["spec"]["initContainers"][0] | {"name": "outro"})


def _ephemeral(pod):
    pod["spec"]["ephemeralContainers"] = [{"name": "depuracao", "image": "busybox"}]


def _as_dockerd(pod):
    """O nome e a imagem do dockerd só abrem exceção entre os contêineres comuns."""
    policy = kubectl("get", "validatingadmissionpolicy", "ra-exec-microvm", "-o", "yaml").stdout
    image = re.search(r"c\.image in \['([^']+)'", policy).group(1)
    pod["spec"]["initContainers"][0].update(name="dockerd", image=image, securityContext={"privileged": True})


SECURITY = ("securityContext",)
REFUSED = {
    "dois containers de inicialização": _second,
    "outro nome": _set((), name="outro"),
    "a imagem do agente": lambda pod: _set((), image=pod["spec"]["containers"][0]["image"] + "-outra")(pod),
    "a mesma imagem com outra tag": lambda pod: _set((), image=pod["spec"]["initContainers"][0]["image"] + "1")(pod),
    "um que continua rodando": _set((), restartPolicy="Always"),
    "privilegiado": _set(SECURITY, privileged=True, allowPrivilegeEscalation=True),
    "com escalada de privilégio": _set(SECURITY, allowPrivilegeEscalation=True),
    "root": _set(SECURITY, runAsUser=0),
    "sem a garantia de não ser root": _set(SECURITY, runAsNonRoot=False),
    "uma capability a mais": _set((*SECURITY, "capabilities"), add=["NET_ADMIN"]),
    "sem largar as capabilities": _set((*SECURITY, "capabilities"), drop=[]),
    "uma porta do host": _set((), ports=[{"containerPort": 80, "hostPort": 80}]),
    "no lugar do dockerd": _as_dockerd,
    "num pod auxiliar": _labels(**{"remote-agents.helper": "copy-volume"}),
    "numa vaga pronta": _labels(**{"remote-agents.slot": "sbx-1"}),
    "no editor": _labels(**{"remote-agents.web-editor": "true"}),
}


def check(ref):
    """Confere com o StatefulSet da sandbox, que precisa ter a conferência do login."""
    found = kubectl("-n", "ra-exec", "get", "statefulset", ref, "-o", "json")
    template = json.loads(found.stdout)["spec"]["template"]
    pod = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "conferencia-da-politica", "labels": template["metadata"]["labels"]}, "spec": template["spec"]}
    # Os discos do StatefulSet têm nome por pod; aqui basta que o volume exista.
    named = {v["name"] for v in pod["spec"]["volumes"]}
    for c in pod["spec"]["containers"]:
        for mount in c.get("volumeMounts", []) + [{"name": d["name"]} for d in c.get("volumeDevices", [])]:
            if mount["name"] not in named:
                named.add(mount["name"])
                pod["spec"]["volumes"].append({"name": mount["name"], "emptyDir": {}})

    def ask(change):
        body = copy.deepcopy(pod)
        change(body)
        return kubectl("create", "-n", "ra-exec", "--dry-run=server", "-f", "-", stdin=json.dumps(body))

    out = ask(lambda pod: None)
    if out.returncode:
        fail(f"a política recusa o pod da plataforma: {out.stderr}")
    print("ok: a política aceita o pod que a plataforma cria", flush=True)
    for name, change in REFUSED.items():
        out = ask(change)
        # Tem de ser a política, e não um pod que a API já não aceitaria.
        if out.returncode == 0 or "ra-exec-microvm" not in out.stderr:
            fail(f"a política deveria recusar {name}: {out.stdout}{out.stderr}")
    print(f"ok: e recusa {len(REFUSED)} variações do container que confere o login", flush=True)
    # A API só aceita efêmeros num pod que existe.
    live = json.loads(kubectl("-n", "ra-exec", "get", "pod", f"{ref}-0", "-o", "json").stdout)
    _ephemeral(live)
    out = kubectl("replace", "--raw", f"/api/v1/namespaces/ra-exec/pods/{ref}-0/ephemeralcontainers?dryRun=All", "-f", "-", stdin=json.dumps(live))
    if out.returncode == 0 or "ra-exec-microvm" not in out.stderr:
        fail(f"containers temporários deveriam ser recusados: {out.stdout[:300]}{out.stderr}")
    print("ok: e os containers temporários", flush=True)
