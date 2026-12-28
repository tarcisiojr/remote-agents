#!/bin/sh
# Instala o chart num cluster kind descartável e testa a plataforma e o provider.
# KEEP=1 mantém o cluster no final.
set -eu
CLUSTER=remote-agents-test
. deploy/k8s/cluster.sh

# O segundo nó só entra no último teste. Os dois montam a mesma pasta, que faz as vezes de um
# armazenamento ReadWriteMany; quem a cria é o Docker, na máquina em que ele roda.
cat > "$DIR/kind.yaml" <<'Y'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - { role: control-plane, extraMounts: [&login { hostPath: /tmp/remote-agents-login-test, containerPath: /login-test }] }
  - { role: worker, extraMounts: [*login] }
Y
KIND_CONFIG="$DIR/kind.yaml"
create_cluster
if [ "$(kubectl get nodes -o name | wc -l)" -lt 2 ]; then
  echo "O cluster $CLUSTER é de antes do segundo nó. Apague-o e rode de novo: kind delete cluster --name $CLUSTER" >&2
  KEEP=1 # quem o apaga é quem o guardou
  exit 1
fi
kind load docker-image --name "$CLUSTER" remote-agents/sandbox:dev remote-agents/web:dev remote-agents/web-editor:dev \
  remote-agents/agent-claude:dev remote-agents/agent-opencode:dev \
  remote-agents-relay:latest remote-agents-egress:latest remote-agents-controlplane:latest
prepare_platform
helm upgrade --install remote-agents deploy/helm/remote-agents -n ra-control -f deploy/k8s/test-values.yaml --wait --timeout 3m || {
  kubectl -n ra-control get pods; kubectl -n ra-control logs deploy/controlplane --tail 20; exit 1
}

forward_web
python3 deploy/k8s/test-e2e.py

# As vagas prontas: liga uma, usa e desliga.
ready_slots() {
  helm upgrade remote-agents deploy/helm/remote-agents -n ra-control -f deploy/k8s/test-values.yaml \
    --set sandboxes.readySlots="$1" --wait --timeout 3m
  forward_web
}
ready_slots 1
python3 deploy/k8s/test-ready-slots.py use
ready_slots 0
python3 deploy/k8s/test-ready-slots.py off

# O teste usa a service account do control plane, com o RBAC de produção.
kubectl -n ra-control create token controlplane > "$DIR/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$DIR/ca.crt"
real_test() {
  RA_TEST_KUBE_URL="$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')" \
  RA_TEST_KUBE_TOKEN="$DIR/token" RA_TEST_KUBE_CA="$DIR/ca.crt" RA_TEST_RELAY_CA="$DIR/relay.crt" \
  go test -count=1 -v -timeout 15m -run "$1" ./internal/controlplane/provider
}
real_test 'TestKubernetesReal$'
real_test 'TestKubernetesRealVagaPronta$'
real_test 'TestKubernetesRealEsperaPeloNo$'

# Duas sandboxes da mesma pessoa em nós diferentes, com o login numa classe só dele.
docker exec "$CLUSTER-worker" chmod 1777 /login-test
kubectl taint nodes --all node-role.kubernetes.io/control-plane- 2>/dev/null || true
kubectl delete pv ra-login-test --ignore-not-found
kubectl apply -f - <<'Y'
apiVersion: v1
kind: PersistentVolume
metadata: { name: ra-login-test }
spec:
  storageClassName: ra-login-test
  accessModes: [ReadWriteMany]
  capacity: { storage: 1Gi }
  hostPath: { path: /login-test }
Y
real_test 'TestKubernetesRealLoginEmDoisNos$'
