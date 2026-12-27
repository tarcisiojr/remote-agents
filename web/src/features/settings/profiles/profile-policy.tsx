import { useMutation, useQuery } from "@tanstack/react-query"
import { toast } from "sonner"

import { Skeleton } from "@/components/ui/skeleton"
import { api, type ProfilePolicy, type TeamProfilePolicy as TeamPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { CountField } from "../count-field"
import { DraftForm } from "../draft-form"
import { LoadError } from "../load-error"
import { SettingsList, SwitchRow } from "../settings-list"
import { SettingsGroupBlock } from "../settings-section"
import { useRefreshProfiles } from "./use-refresh-profiles"
import { useCheckedSave } from "../use-checked-save"
import { useDraft } from "../use-draft"
import { allWhole, WHOLE_NUMBERS } from "../whole-numbers"

/** Regras da organização para todos os perfis. */
export function OrganizationProfilePolicy() {
  const policy = useQuery({ queryKey: queryKeys.profilePolicy, queryFn: () => api.getProfilePolicy() })
  return (
    <SettingsGroupBlock title="Regras da organização">
      {policy.isPending && <Skeleton className="h-40 w-full" />}
      {policy.isError && <LoadError what="as regras" error={policy.error} onRetry={() => void policy.refetch()} />}
      {policy.data && <PolicyForm policy={policy.data} />}
    </SettingsGroupBlock>
  )
}

function PolicyForm({ policy }: { policy: ProfilePolicy }) {
  const refresh = useRefreshProfiles()
  const { draft, set, accepted, form } = useDraft(policy)
  const checked = useCheckedSave(
    queryKeys.profilePolicy,
    () => api.getProfilePolicy(),
    (now) => now
  )
  const whole = allWhole(draft)
  const save = useMutation({
    mutationFn: () => checked(policy, draft, () => api.setProfilePolicy(draft)),
    onSuccess: async () => {
      accepted()
      await refresh()
      toast.success("Regras salvas")
    },
    onError: toastError("Não foi possível salvar as regras"),
  })
  return (
    <DraftForm
      aria-label="Regras dos perfis"
      {...form}
      invalid={!whole}
      effect={
        !whole && (
          <p role="status" className="text-sm">
            {WHOLE_NUMBERS}
          </p>
        )
      }
      pending={save.isPending}
      onSave={() => save.mutate()}
    >
      <SettingsList>
        <SwitchRow
          id="policy-personal"
          label="Skills pessoais"
          help="Cada pessoa leva as próprias skills às sandboxes dela. Desligar não apaga as que existem."
          disabled={save.isPending}
          checked={draft.personalSkills}
          onChange={(personalSkills) => set({ personalSkills })}
        />
        <SwitchRow
          id="policy-commands"
          label="Skills com scripts e comandos"
          help="Ligado, uma skill do time ou da organização pode rodar código com as contas e variáveis de quem a usa. Desligado, elas são recusadas ao salvar, e as que já existem deixam de ser entregues."
          disabled={save.isPending}
          checked={draft.commands}
          onChange={(commands) => set({ commands })}
        />
        <SwitchRow
          id="policy-playbooks"
          label="Playbooks pessoais"
          help="Cada pessoa guarda pedidos prontos só dela. Desligar não apaga os que existem nem para o que já roda com eles."
          disabled={save.isPending}
          checked={draft.personalPlaybooks}
          onChange={(personalPlaybooks) => set({ personalPlaybooks })}
        />
        <SwitchRow
          id="policy-mcp"
          label="Servidores MCP pessoais"
          help="Cada pessoa cadastra os próprios, com a credencial dela, para as sandboxes dela. Os da organização e dos times não dependem disto."
          disabled={save.isPending}
          checked={draft.personalMcp}
          onChange={(personalMcp) => set({ personalMcp })}
        />
        <SwitchRow
          id="policy-mcp-logins"
          label="Servidores MCP com o login de cada pessoa"
          help="Cada pessoa entra com a própria conta (OAuth), e os agentes dela agem ali em nome dela. O token fica na plataforma e não chega à sandbox. Desligar corta na hora também os que já existem."
          disabled={save.isPending}
          checked={draft.mcpLogins}
          onChange={(mcpLogins) => set({ mcpLogins })}
        />
        <CountField
          id="policy-skills"
          label="Skills por perfil"
          max={100}
          disabled={save.isPending}
          value={draft.maxSkills}
          onChange={(maxSkills) => set({ maxSkills })}
        >
          O nome e a descrição de cada uma ocupam o contexto de toda sessão.
        </CountField>
        <CountField
          id="policy-max-playbooks"
          label="Playbooks por perfil"
          max={200}
          disabled={save.isPending}
          value={draft.maxPlaybooks}
          onChange={(maxPlaybooks) => set({ maxPlaybooks })}
        >
          Não vão para as sandboxes, e por isso não contam no tamanho do perfil.
        </CountField>
        <CountField
          id="policy-files"
          label="Arquivos por skill"
          max={200}
          disabled={save.isPending}
          value={draft.maxFiles}
          onChange={(maxFiles) => set({ maxFiles })}
        >
          Conta o SKILL.md.
        </CountField>
        <CountField
          id="policy-file-kb"
          label="Tamanho de cada arquivo, em KB"
          min={16}
          max={1024}
          disabled={save.isPending}
          value={draft.maxFileKb}
          onChange={(maxFileKb) => set({ maxFileKb })}
        >
          De 16 a 1.024.
        </CountField>
        <CountField
          id="policy-level-kb"
          label="Tamanho de cada perfil, em KB"
          min={64}
          max={4096}
          disabled={save.isPending}
          value={draft.maxLevelKb}
          onChange={(maxLevelKb) => set({ maxLevelKb })}
        >
          De 64 a 4.096. Soma as instruções e todas as skills.
        </CountField>
        <CountField
          id="policy-mcp-servers"
          label="Servidores MCP por perfil"
          max={50}
          disabled={save.isPending}
          value={draft.maxMcpServers}
          onChange={(maxMcpServers) => set({ maxMcpServers })}
        >
          As ferramentas de cada um ocupam o contexto de toda sessão.
        </CountField>
        <CountField
          id="policy-mcp-kb"
          label="Resposta de um servidor MCP, em KB"
          min={16}
          max={8192}
          disabled={save.isPending}
          value={draft.maxMcpKb}
          onChange={(maxMcpKb) => set({ maxMcpKb })}
        >
          De 16 a 8.192. Uma resposta maior é recusada, e o agente fica sabendo.
        </CountField>
        <CountField
          id="policy-mcp-seconds"
          label="Espera por um servidor MCP, em segundos"
          min={5}
          max={600}
          disabled={save.isPending}
          value={draft.mcpSeconds}
          onChange={(mcpSeconds) => set({ mcpSeconds })}
        >
          De 5 a 600.
        </CountField>
      </SettingsList>
    </DraftForm>
  )
}

/** O que o time restringe das regras da organização. */
export function TeamProfilePolicy({ teamId }: { teamId: string }) {
  const organization = useQuery({ queryKey: queryKeys.profilePolicy, queryFn: () => api.getProfilePolicy() })
  const team = useQuery({
    queryKey: queryKeys.teamProfilePolicy(teamId),
    queryFn: () => api.getTeamProfilePolicy(teamId),
  })
  const failed = organization.error ?? team.error
  return (
    <SettingsGroupBlock title="Regras do time">
      {failed && (
        <LoadError
          what="as regras do time"
          error={failed}
          onRetry={() => void Promise.all([organization.refetch(), team.refetch()])}
        />
      )}
      {!failed && !(organization.data && team.data) && <Skeleton className="h-20 w-full" />}
      {organization.data && team.data && (
        <TeamPolicyForm teamId={teamId} organization={organization.data} policy={team.data} />
      )}
    </SettingsGroupBlock>
  )
}

const TEAM_RULES: { key: keyof TeamPolicy; label: string; help: string }[] = [
  {
    key: "personalSkills",
    label: "Skills pessoais",
    help: "Desligado, as sandboxes deste time não recebem as skills de cada pessoa.",
  },
  {
    key: "commands",
    label: "Skills com scripts e comandos",
    help: "Desligado, as que rodam código não chegam às sandboxes deste time, nem as da organização.",
  },
  {
    key: "personalPlaybooks",
    label: "Playbooks pessoais",
    help: "Desligado, no que é deste time só se usam os playbooks do time e os da organização.",
  },
  {
    key: "personalMcp",
    label: "Servidores MCP pessoais",
    help: "Desligado, as sandboxes deste time não recebem os servidores de cada pessoa.",
  },
  {
    key: "mcpLogins",
    label: "Servidores MCP com o login de cada pessoa",
    help: "Desligado, as sandboxes deste time não alcançam os servidores que pedem a conta de cada pessoa.",
  },
]

function TeamPolicyForm({
  teamId,
  organization,
  policy,
}: {
  teamId: string
  organization: ProfilePolicy
  policy: TeamPolicy
}) {
  const refresh = useRefreshProfiles()
  const { draft, set, accepted, form } = useDraft(policy, (a, b) => TEAM_RULES.every(({ key }) => a[key] === b[key]))
  const checked = useCheckedSave(
    queryKeys.teamProfilePolicy(teamId),
    () => api.getTeamProfilePolicy(teamId),
    (now) => now
  )
  const save = useMutation({
    mutationFn: () => checked(policy, draft, () => api.setTeamProfilePolicy(teamId, draft)),
    onSuccess: () => {
      accepted()
      toast.success("Regras do time salvas")
    },
    // Também na recusa: a organização pode ter restringido agora.
    onSettled: refresh,
    onError: toastError("Não foi possível salvar as regras do time"),
  })
  return (
    <DraftForm aria-label="Regras do time" {...form} pending={save.isPending} onSave={() => save.mutate()}>
      <SettingsList>
        {TEAM_RULES.map(({ key, label, help }) => (
          <SwitchRow
            key={key}
            id={`team-policy-${key}`}
            label={label}
            help={organization[key] ? help : "Desligado para toda a organização, e o time só pode restringir."}
            checked={organization[key] && draft[key]}
            disabled={!organization[key] || save.isPending}
            onChange={(on) => set({ [key]: on })}
          />
        ))}
      </SettingsList>
    </DraftForm>
  )
}
