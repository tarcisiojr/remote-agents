import { SettingsSection } from "../settings-section"
import { NetworkBlocks } from "./network-blocks"
import { NetworkGrants } from "./network-grants"
import { NetworkHosts } from "./network-hosts"
import { NetworkIdentityAlert } from "./network-identity"
import { NetworkRequests } from "./network-requests"

/** Destinos da internet que as sandboxes alcançam pelo proxy de saída. */
export function NetworkSection() {
  return (
    <SettingsSection
      id="network"
      title="Rede"
      description="Destinos da internet que as sandboxes podem acessar. O proxy de saída recusa todo o resto. Mudanças valem para todas as sandboxes em até 15 segundos."
    >
      <NetworkIdentityAlert />
      <NetworkRequests />
      <NetworkBlocks />
      <NetworkHosts />
      <NetworkGrants />
    </SettingsSection>
  )
}
