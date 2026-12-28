"""Testes do chart que não precisam de cluster. Rode com make chart-test."""
import json
import pathlib
import re
import subprocess
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]
CHART = ROOT / "deploy/helm/remote-agents"
KYVERNO = ("--api-versions", "policies.kyverno.io/v1/ImageValidatingPolicy")
A, B = "sha256:" + "a" * 64, "sha256:" + "b" * 64
PLATFORM = ("controlplane", "relay", "egress", "web", "sandbox", "dockerd", "web-editor")
CLUSTER_REGISTRY = "10.43.250.250:5000/remote-agents"


def render(*args, images=True, only="signatures"):
    command = ["helm", "template", "ra", CHART, "-n", "ra-control", "--set", "publicURL=https://agents.example.com",
               "--set", "existingSecret=s,relay.tlsSecret=t,auth.mode=dev"]
    if images:
        for name in PLATFORM:
            command += ["--set", f"images.{name}=registry.example.com/ra/{name}:1@{A}"]
    if only:
        command += ["--show-only", f"templates/{only}.yaml"]
    return subprocess.run([*command, *args], capture_output=True, text=True)


def signatures(*args, **options):
    return render("--set", "imageSignatures.enabled=true", *KYVERNO, *args, **options)


REGISTRY = ("--set", "registry.enabled=true,sandboxes.docker.enabled=true,sandboxes.runtimeClass=kata,"
            f"registry.image=registry:2.8.3@{A}")


class HighAvailabilityTest(unittest.TestCase):
    ON = ("--set", "highAvailability.enabled=true,openbaoURL=http://bao:8200")

    def chart(self, *args, only=None):
        out = render(*args, images=False, only=only)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def deployment(self, app, *args):
        docs = self.chart(*args, only=app).split("\n---\n")
        return next(d for d in docs if "kind: Deployment" in d and f"name: {app} " in d)

    def test_off_by_default(self):
        out = self.chart()
        for text in ("remote-agents.active", "remote-agents.standby", "CP_STANDBY", "RELAY_STANDBY", "controlplane-turn", "PodDisruptionBudget", "ValidatingAdmissionPolicy", "topologySpread", "active-route"):
            self.assertNotIn(text, out)
        for app in ("controlplane", "relay"):
            self.assertIn("type: Recreate", self.deployment(app))

    def test_two_replicas_in_two_nodes(self):
        for app in ("controlplane", "relay", "web"):
            on = self.deployment(app, *self.ON)
            self.assertIn("replicas: 2", on)
            self.assertIn("whenUnsatisfiable: DoNotSchedule", on)
            self.assertIn("minDomains: 2", on)
            loose = self.deployment(app, *self.ON, "--set", "highAvailability.distinctNodes=false")
            self.assertIn("whenUnsatisfiable: ScheduleAnyway", loose)
            self.assertNotIn("minDomains", loose)  # o Kubernetes recusa os dois juntos

    def test_only_the_active_replica_gets_traffic(self):
        out = self.chart(*self.ON)
        for app in ("controlplane", "relay"):
            self.assertRegex(out, rf"selector: \{{ app: {app}, remote-agents.active: .true. \}}")
            self.assertNotIn("type: Recreate", self.deployment(app, *self.ON))
        self.assertEqual(out.count("kind: PodDisruptionBudget"), 3)

    def test_relay_competes_through_every_controlplane(self):
        relay = self.deployment("relay", *self.ON, "--set", "highAvailability.leaseSeconds=30")
        for text in ('remote-agents.standby: "true"', '{ name: RELAY_STANDBY, value: "true" }', '{ name: RELAY_STANDBY_TTL, value: "30s" }',
                     'value: "http://controlplane-turn:8090"', "status.podIP", "path: /readyz", "path: /healthz"):
            self.assertIn(text, relay)
        docs = self.chart(*self.ON, only="availability").split("\n---\n")
        turn = next(d for d in docs if "name: controlplane-turn " in d)
        self.assertIn("publishNotReadyAddresses: true", turn)  # a que espera também leva a vez
        self.assertIn("clusterIP: None", turn)
        self.assertNotIn("remote-agents.active", turn)

    def test_permission_comes_with_its_limit(self):
        out = self.chart(*self.ON, only="availability")
        self.assertIn("resources: [pods], verbs: [list, patch]", out)
        for kind in ("ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"):
            self.assertIn(f"kind: {kind}\n", out)
        self.assertIn("validationActions: [Deny]", out)
        self.assertIn("failurePolicy: Fail", out)

    def test_refuses_what_would_not_work(self):
        for text, args in {
            "exige openbaoURL": ("--set", "highAvailability.enabled=true"),
            "highAvailability.leaseSeconds": (*self.ON, "--set", "highAvailability.leaseSeconds=5"),
        }.items():
            out = render(*args, images=False, only=None)
            self.assertNotEqual(out.returncode, 0)
            self.assertIn(text, out.stderr)


class EgressTest(unittest.TestCase):
    def chart(self, *args):
        return render(*args, images=False, only="egress")

    def test_the_old_one_leaves_only_after_the_new_one_is_ready(self):
        out = self.chart().stdout
        self.assertIn("rollingUpdate: { maxSurge: 1, maxUnavailable: 0 }", out)
        self.assertRegex(out, r"livenessProbe: .*path: /healthz")
        self.assertRegex(out, r"readinessProbe: .*path: /readyz")

    def test_open_connections_have_time_to_finish(self):
        for args, drain in ((), 300), (("--set", "egress.drainSeconds=0"), 0), (("--set", "egress.drainSeconds=3600"), 3600):
            out = self.chart(*args).stdout
            self.assertIn(f'name: EGRESS_DRAIN_TIMEOUT, value: "{drain}s"', out)
            before = int(re.search(r'EGRESS_LINGER, value: "(\d+)s"', out)[1])
            self.assertGreater(int(re.search(r"terminationGracePeriodSeconds: (\d+)", out)[1]), before + drain)
        for bad in ("-1", "3601", "1.5", "5m"):
            self.assertIn("de 0 a 3600", self.chart("--set", f"egress.drainSeconds={bad}").stderr)

    def test_does_not_need_a_newer_kubernetes(self):
        # O preStop com sleep só existe a partir do 1.30: quem espera é o próprio proxy.
        old, new = (self.chart("--kube-version", version).stdout for version in ("1.29.0", "1.31.0"))
        self.assertIn("kind: Deployment", old)
        self.assertEqual(old, new)
        self.assertNotIn("preStop", old)

    def test_a_control_plane_that_fails_is_blamed_first(self):
        for args in (), ("--set", "controlplane.startupMinutes=90"):
            limits = [int(re.search(r"progressDeadlineSeconds: (\d+)", render(*args, images=False, only=app).stdout)[1]) for app in ("controlplane", "egress")]
            self.assertLess(*limits)


class SandboxVolumesTest(unittest.TestCase):
    def variable(self, name, *args):
        out = render(*args, images=False, only="controlplane")
        self.assertEqual(out.returncode, 0, out.stderr)
        return re.findall(rf'name: {name}, value: "(.*?)"', out.stdout)

    def test_login_size(self):
        self.assertEqual(self.variable("CP_KUBE_LOGIN_SIZE"), ["1Gi"])
        self.assertEqual(self.variable("CP_KUBE_LOGIN_SIZE", "--set", "sandboxes.loginSize=10Gi"), ["10Gi"])

    def test_login_storage_class(self):
        only_login = ("--set", "sandboxes.loginStorageClass=arquivos")
        self.assertEqual(self.variable("CP_KUBE_LOGIN_STORAGE_CLASS"), [""])
        self.assertEqual(self.variable("CP_KUBE_LOGIN_STORAGE_CLASS", *only_login), ["arquivos"])
        self.assertEqual(self.variable("CP_KUBE_STORAGE_CLASS", *only_login), [""])

    def test_start_timeout(self):
        self.assertEqual(self.variable("CP_KUBE_START_TIMEOUT"), ["3m"])
        self.assertEqual(self.variable("CP_KUBE_START_TIMEOUT", "--set", "sandboxes.startTimeout=5m"), ["5m"])
        self.assertEqual(self.variable("CP_KUBE_START_LIMIT"), ["15m"])
        self.assertEqual(self.variable("CP_KUBE_START_LIMIT", "--set", "sandboxes.startLimit=30m"), ["30m"])

    def test_ready_slots(self):
        self.assertEqual(self.variable("CP_KUBE_READY_SLOTS"), ["0"])
        self.assertEqual(self.variable("CP_KUBE_SLOT_PRIORITY_CLASS"), [])
        two = ("--set", "sandboxes.readySlots=2")
        self.assertEqual(self.variable("CP_KUBE_READY_SLOTS", *two), ["2"])
        self.assertEqual(self.variable("CP_KUBE_SLOT_PRIORITY_CLASS", *two), ["ra-exec-ready-slot"])
        for bad in ("11", "-1", "1.5", "muitas"):
            self.assertIn("de 0 a 10", render("--set", f"sandboxes.readySlots={bad}", images=False, only="controlplane").stderr)

    def test_ready_slot_memory(self):
        name, one = "CP_KUBE_READY_SLOT_MEMORY_MB", ("--set", "sandboxes.readySlots=1")
        self.assertEqual(self.variable(name), [])
        self.assertEqual(self.variable(name, *one), ["2048"])
        for mb in ("512", "4096", "262144"):
            self.assertEqual(self.variable(name, *one, "--set", f"sandboxes.readySlotMemoryMB={mb}"), [mb])
        for bad in ("511", "262145", "4Gi", "-1", "4096.5"):
            out = render(*one, "--set", f"sandboxes.readySlotMemoryMB={bad}", images=False, only="controlplane")
            self.assertIn("de 512 a 262144", out.stderr)

    def test_ready_slots_change_only_their_own_priority(self):
        off, on = ({d.strip() for d in render(*args, images=False, only="sandboxes").stdout.split("\n---\n")}
                   for args in ((), ("--set", "sandboxes.readySlots=1")))
        [added] = {d.removeprefix("---\n") for d in on} - {d.removeprefix("---\n") for d in off}
        self.assertEqual(len(on), len(off) + 1, "a rede e as permissões das sandboxes não mudam")
        self.assertIn("kind: PriorityClass", added)
        self.assertIn("name: ra-exec-ready-slot\nvalue: -10\npreemptionPolicy: Never", added)

    def test_reads_events_only_where_the_sandboxes_are(self):
        out = render(images=False, only=None)
        self.assertEqual(out.returncode, 0, out.stderr)
        granting = [d for d in out.stdout.split("\n---\n") if "resources: [events]" in d]
        self.assertEqual(len(granting), 1)
        self.assertIn("kind: Role\n", granting[0])
        self.assertIn("namespace: ra-exec", granting[0])
        self.assertIn("resources: [events], verbs: [list]", granting[0])


class WebEditorTest(unittest.TestCase):
    IMAGE = f"registry.example.com/ra/web-editor:1@{A}"

    def chart(self, *args, **options):
        out = render(*args, **options)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def test_leaves_only_through_the_relay_and_the_proxy(self):
        policy = next(d for d in self.chart(only="sandboxes").split("\n---\n") if "name: web-editor-egress" in d)
        self.assertIn("{ key: remote-agents.web-editor, operator: Exists }", policy)
        self.assertEqual(re.findall(r"app: (\w+) .*?port: (\d+)", policy, re.S), [("egress", "3128"), ("relay", "8080")])

    def test_the_cluster_accepts_only_its_image(self):
        self.assertIn(f"orValue('') == '{self.IMAGE}'", self.chart(*REGISTRY, only="docker"))
        self.assertNotIn("web-editor", self.chart(*REGISTRY, "--set", "images.web-editor=", only="docker"))

    def test_an_installation_without_it(self):
        self.assertIn(f'CP_WEB_EDITOR_IMAGE, value: "{self.IMAGE}"', self.chart(only="controlplane"))
        off = ("--set", "images.web-editor=")
        self.assertIn('CP_WEB_EDITOR_IMAGE, value: "" ', self.chart(*off, only="controlplane"))
        self.assertNotIn("web-editor", self.chart("--set", "imageSignatures.enabled=true", *KYVERNO, *off))

    def test_built_in_the_cluster_it_needs_a_digest(self):
        out = render(*REGISTRY, "--set", f"sandboxes.requireDigest=true,images.web-editor={CLUSTER_REGISTRY}/web-editor:1", only="scan")
        self.assertIn("exige images.web-editor por digest", out.stderr)


class LoginCheckTest(unittest.TestCase):
    """O que a política aceita de verdade é provado num cluster, por admission.py."""
    def policy(self, *args):
        out = render(*REGISTRY, *args, only="docker")
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def test_only_the_platform_image(self):
        self.assertIn(f"c.?image.orValue('') in ['registry.example.com/ra/sandbox:1@{A}']", self.policy())
        self.assertIn(f"in ['r.example.com/sandbox:0', 'registry.example.com/ra/sandbox:1@{A}']",
                      self.policy("--set", "images.previousSandbox={r.example.com/sandbox:0}"))

    def test_the_same_locks_for_both_lists(self):
        rule = next(e for e in re.findall(r"expression: >-\n(.*?)\n      message", self.policy(), re.S) if "'dockerd'" in e)
        agent, check = re.split(r"\n\s+&& object\.spec\.\?initContainers\.orValue\(\[\]\)\.all\(c, ", rule)
        self.assertNotIn("dockerd", check)
        self.assertIn(" ".join(check.split()).removesuffix(")"), " ".join(agent.split()))

    def test_the_control_plane_uses_the_same_image(self):
        self.assertIn(f'CP_SANDBOX_IMAGE, value: "registry.example.com/ra/sandbox:1@{A}"', render(only="controlplane").stdout)


class SignaturesTest(unittest.TestCase):
    def policy(self, *args):
        out = signatures(*args)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def refused(self, text, *args, **options):
        out = signatures(*args, **options)
        self.assertNotEqual(out.returncode, 0, "o chart deveria recusar")
        self.assertIn(text, out.stderr)

    def patterns(self, *args):
        """As expressões do que precisa de assinatura e do que entra só por digest."""
        found = re.findall(r"i\.matches\(r'([^']+)'\)", self.policy(*args))
        return [re.compile(p) for p in found]

    def test_off_by_default(self):
        out = render(only=None, images=False)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertNotIn("kyverno", out.stdout.lower())

    def test_says_what_is_missing(self):
        out = render("--set", "imageSignatures.enabled=true")
        self.assertIn("exige o Kyverno 1.20 ou mais novo", out.stderr)
        self.refused("images.controlplane por digest", images=False)
        self.refused("images.agents.claude por digest", "--set", "images.agents.claude=r.example.com/claude:1")
        self.refused("images.previousDockerd[0] por digest", "--set", "images.previousDockerd={r.example.com/dockerd:1}")
        self.refused("images.previousSandbox[0] por digest", "--set", "images.previousSandbox={r.example.com/sandbox:1}")
        self.refused("registry.image por digest", *REGISTRY, "--set", "registry.image=registry:2.8.3")
        self.refused("identity e issuer", "--set", "imageSignatures.identity=")
        self.refused("identity e issuer", "--set", "imageSignatures.issuer=")
        self.refused("chave pública em PEM", "--set", "imageSignatures.publicKey=abc")
        self.refused("vai de 1 a 30", "--set", "imageSignatures.timeoutSeconds=31")
        self.refused("exige tuf.root", "--set", "imageSignatures.tuf.mirror=https://tuf.example.com")

    def test_platform_images_cannot_skip_the_signature(self):
        self.refused("não pode ser aceito só por digest", "--set", "imageSignatures.trusted={registry.example.com/ra/web}")

    def test_which_images_need_a_signature(self):
        signed, unsigned = self.patterns(*REGISTRY, "--set", f"images.agents.claude=r.example.com:8443/claude:1@{A}",
                                         "--set", "imageSignatures.repositories={old.example.com/ra/web}",
                                         "--set", "imageSignatures.trusted={r.example.com/backup:1}")
        for image in (f"registry.example.com/ra/web:1@{A}", f"registry.example.com/ra/web@{B}",
                      f"registry.example.com/ra/sandbox:0.6.0@{B}", f"old.example.com/ra/web@{A}"):
            self.assertRegex(image, signed)
            self.assertNotRegex(image, unsigned)
        for image in (f"r.example.com:8443/claude:2@{B}", f"r.example.com/backup:9@{B}", f"registry@{A}",
                      f"{CLUSTER_REGISTRY}/blueprint-abc:3@{A}", f"{CLUSTER_REGISTRY}/agent-acme:1@{A}"):
            self.assertRegex(image, unsigned)
            self.assertNotRegex(image, signed)
        for image in ("registry.example.com/ra/web:1", f"registry.example.com/ra/web/x@{A}", f"registry-example.com/ra/web@{A}",
                      f"evil.example.com/registry.example.com/ra/web@{A}", f"registry.example.com/ra/web@{A}\n",
                      f"registry.example.com/ra/web@{A}0", f"{CLUSTER_REGISTRY}/blueprint-abc:3",
                      f"{CLUSTER_REGISTRY}/blueprint-abc/x@{A}", f"{CLUSTER_REGISTRY}/sandbox@{A}", f"x/registry@{A}"):
            # O $ do CEL é o fim do texto; o do Python aceita uma quebra de linha antes.
            for pattern in (signed, unsigned):
                self.assertIsNone(re.fullmatch(pattern.pattern.removesuffix("$"), image), image)

    def test_who_signs(self):
        self.assertIn('subjectRegExp: "^(?:https://github\\\\.com/acme/.*)$"',
                      self.policy("--set-string", r"imageSignatures.identity=https://github\\.com/acme/.*"))
        key = "-----BEGIN PUBLIC KEY-----\nabc\n-----END PUBLIC KEY-----\n"
        out = self.policy("--set-json", "imageSignatures.publicKey=" + json.dumps(key))
        self.assertIn("insecureIgnoreTlog: true", out)
        self.assertNotIn("keyless", out)
        # Sem a chave própria, o registro de transparência é sempre exigido.
        self.assertNotIn("insecure", self.policy())

    def test_audit_only_blocks_nothing(self):
        self.assertIn("validationActions: [Deny]", self.policy())
        self.assertIn("failurePolicy: Fail", self.policy())
        out = self.policy("--set", "imageSignatures.auditOnly=true")
        self.assertIn("validationActions: [Audit]", out)
        self.assertIn("failurePolicy: Ignore", out)

    def test_kyverno_reaches_the_registry(self):
        rule = "kubernetes.io/metadata.name: kyverno"
        self.assertIn(rule, signatures(*REGISTRY, only="registry").stdout)
        self.assertNotIn(rule, render(*REGISTRY, only="registry").stdout)


if __name__ == "__main__":
    unittest.main()
