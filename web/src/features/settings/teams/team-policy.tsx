import { useId, useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { Input } from "@/components/ui/input"
import { api, type Organization, type Team, type TeamPolicy } from "@/lib/api"
import { labelError } from "@/lib/authorship"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { DraftForm } from "../draft-form"
import { DuplicateButton } from "../duplicate/row-menu"
import { SettingRow, SettingsList, SwitchRow } from "../settings-list"
import { SettingsGroupBlock } from "../settings-section"
import { OrganizationAuthorship, TeamAuthorship } from "./authorship-options"
import { OrganizationRepos, TeamRepos } from "./level-repos"
import { OrganizationSharing, TeamSharing } from "./sharing-options"
import { TeamLimits } from "./team-limits"
import { useRefreshTeams } from "./use-refresh-teams"
import { TeamGroup } from "./team-group"

const MAINTAINERS = "Maintainers agem no que é dos colegas de time"
const MOVERS = "Quem move cartões no quadro pode comandar o agente"

/** O que se salva junto: o nome e as regras. */
interface Rules {
  name: string
  policy: TeamPolicy
}

const labelOf = (rules: Rules) => rules.policy.authorship?.label?.trim() ?? ""

/** O rascunho do nome e das regras, e o que vai para a API. */
function useRulesDraft(saved: Rules) {
  const [draft, setDraft] = useState(saved)
  const { authorship } = draft.policy
  const next: Rules = {
    name: draft.name.trim(),
    policy:
      authorship?.label === undefined
        ? draft.policy
        : { ...draft.policy, authorship: { ...authorship, label: labelOf(draft) } },
  }
  return {
    draft,
    next,
    changed: !sameRules(next, saved),
    invalid: next.name === "" || !!labelError(labelOf(draft)),
    rename: (name: string) => setDraft({ ...draft, name }),
    set: (to: Partial<TeamPolicy>) => setDraft({ ...draft, policy: { ...draft.policy, ...to } }),
    discard: () => setDraft(saved),
  }
}

/** Compara o que vale: uma regra ausente é a mesma coisa que desligada. */
function sameRules(a: Rules, b: Rules): boolean {
  const keys = new Set([...Object.keys(a.policy), ...Object.keys(b.policy)]) as Set<keyof TeamPolicy>
  const text = (value: unknown) => JSON.stringify(value || undefined)
  return a.name === b.name && [...keys].every((key) => text(a.policy[key]) === text(b.policy[key]))
}

/** Nome, regras e fim do time. */
export function TeamSettings({
  team,
  organization,
  onDuplicate,
}: {
  team: Team
  organization: Organization
  /** Só para quem cria times. */
  onDuplicate?: (from: HTMLElement) => void
}) {
  const refresh = useRefreshTeams()
  const remove = useMutation({
    mutationFn: () => api.deleteTeam(team.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível apagar o time"),
  })
  return (
    <TeamGroup id={`${team.id}-rules`} title="Regras do time">
      {/* A chave recomeça o rascunho quando as regras salvas mudam, também por outra pessoa. */}
      <TeamRules key={JSON.stringify([team.name, team.policy])} team={team} organization={organization} />
      <TeamRepos teamId={team.id} />
      <div className="-ml-2.5 flex flex-wrap gap-1">
        {onDuplicate && <DuplicateButton text name={`o time ${team.name}`} onDuplicate={onDuplicate} />}
        <ConfirmDeleteButton
          label={`Apagar o time ${team.name}`}
          title={`Apagar o time ${team.name}?`}
          description="Sandboxes, automações, blueprints e notas voltam a ser só dos donos. As contas de código do time são apagadas, com os tokens, e as sandboxes que as usavam pedem outra. As variáveis do time também são apagadas, com os valores, e as sessões novas abrem sem elas."
          confirmLabel="Apagar time"
          text="Apagar o time"
          className=""
          disabled={remove.isPending}
          onConfirm={() => remove.mutate()}
        />
      </div>
    </TeamGroup>
  )
}

function TeamRules({ team, organization }: { team: Team; organization: Organization }) {
  const refresh = useRefreshTeams()
  const { draft, next, changed, invalid, rename, set, discard } = useRulesDraft({
    name: team.name,
    policy: team.policy,
  })
  const save = useMutation({
    mutationFn: () => api.updateTeam(team.id, { ...next, revision: team.revision }),
    onSuccess: () => toast.success("Regras do time salvas"),
    // Também na recusa: quem perdeu a vez precisa ver as regras de agora.
    onSettled: refresh,
    onError: toastError("Não foi possível salvar o time"),
  })
  const { policy } = draft
  const above = organization.policy
  return (
    <DraftForm
      aria-label={`Regras do time ${team.name}`}
      className="gap-6"
      changed={changed}
      invalid={invalid}
      pending={save.isPending}
      onSave={() => save.mutate()}
      onDiscard={discard}
    >
      <SettingsList>
        <NameRow label="Nome do time" value={draft.name} onChange={rename} />
        <PolicyRow
          label={MAINTAINERS}
          checked={above.maintainersEdit && policy.maintainersEdit}
          disabled={!above.maintainersEdit || save.isPending}
          help={
            above.maintainersEdit
              ? "Desligado aqui, os maintainers deste time só suspendem e apagam o que é dos colegas."
              : "Desligado para toda a organização, e o time só pode restringir. Os maintainers suspendem e apagam."
          }
          onChange={(maintainersEdit) => set({ maintainersEdit })}
        />
        <PolicyRow
          label="Webhooks levam o que é do time"
          checked={!policy.noWebhooks}
          disabled={save.isPending}
          help="Desligado aqui, o que é do time não sai pelos webhooks dele nem pelos pessoais. Os da organização continuam."
          onChange={(on) => set({ noWebhooks: !on })}
        />
        <PolicyRow
          label="O time usa contas de código próprias"
          checked={!!above.teamAccounts && !policy.noTeamAccounts}
          disabled={!above.teamAccounts || save.isPending}
          help={
            above.teamAccounts
              ? "Desligado aqui, as sandboxes que usam uma conta do time param de falar com o repositório até ele ligar de novo. Nada é apagado."
              : "Desligado para toda a organização, e o time só pode restringir."
          }
          onChange={(on) => set({ noTeamAccounts: !on })}
        />
        <PolicyRow
          label={MOVERS}
          checked={!!above.boardMovers && !policy.noBoardMovers}
          disabled={!above.boardMovers || save.isPending}
          help={
            above.boardMovers
              ? "Desligado aqui, nos gatilhos do time só comanda quem o dono de cada gatilho liberou."
              : "A organização não deixa: só comanda quem o dono de cada gatilho liberou."
          }
          onChange={(on) => set({ noBoardMovers: !on })}
        />
      </SettingsList>
      <TeamLimits limits={policy.limits} disabled={save.isPending} onChange={(limits) => set({ limits })} />
      <TeamSharing
        organization={above.sharing}
        team={policy.sharing}
        disabled={save.isPending}
        onChange={(sharing) => set({ sharing })}
      />
      <TeamAuthorship
        organization={above.authorship}
        team={policy.authorship}
        disabled={save.isPending}
        onChange={(authorship) => set({ authorship })}
      />
    </DraftForm>
  )
}

/** Nome da organização e as regras que valem para todos os times. */
export function OrganizationBlock({ organization }: { organization: Organization }) {
  return (
    <SettingsGroupBlock title="Organização">
      <OrganizationRules key={JSON.stringify([organization.name, organization.policy])} organization={organization} />
      <OrganizationRepos />
    </SettingsGroupBlock>
  )
}

function OrganizationRules({ organization }: { organization: Organization }) {
  const refresh = useRefreshTeams()
  const { draft, next, changed, invalid, rename, set, discard } = useRulesDraft({
    name: organization.name,
    policy: organization.policy,
  })
  const save = useMutation({
    mutationFn: () => api.setOrganization({ ...organization, ...next }),
    onSuccess: () => toast.success("Regras da organização salvas"),
    onSettled: refresh,
    onError: toastError("Não foi possível salvar a organização"),
  })
  const { policy } = draft
  return (
    <DraftForm
      aria-label="Regras da organização"
      className="gap-6"
      changed={changed}
      invalid={invalid}
      pending={save.isPending}
      onSave={() => save.mutate()}
      onDiscard={discard}
    >
      <SettingsList>
        <NameRow label="Nome da organização" value={draft.name} onChange={rename} />
        <PolicyRow
          label={MAINTAINERS}
          checked={policy.maintainersEdit}
          disabled={save.isPending}
          help={
            "Ligado, os maintainers fazem os agentes agirem com a conta dos colegas: retomam sandboxes e mudam e executam " +
            "gatilhos e agendamentos. Também editam os blueprints do time, que executam scripts nas sandboxes de quem os " +
            "usa. Desligado, só suspendem e apagam. Cada time pode desligar."
          }
          onChange={(maintainersEdit) => set({ maintainersEdit })}
        />
        <PolicyRow
          label="Os times podem ter contas de código"
          checked={!!policy.teamAccounts}
          disabled={save.isPending}
          help={
            "Ligado, quem cuida de um time cadastra uma conta de robô que os membros usam sem ver o token, até em " +
            "repositórios que eles não alcançam com a conta deles. Quem cadastra diz em quais. Cada time pode desligar."
          }
          onChange={(teamAccounts) => set({ teamAccounts })}
        />
        {policy.teamAccounts && (
          <PolicyRow
            label="Uma conta de time pode alcançar todos os repositórios"
            checked={!!policy.teamAccountsAnyRepo}
            disabled={save.isPending}
            help={
              "Desligado, cada conta de time tem uma lista de repositórios ou grupos, e as que estão em “todos” param até " +
              "alguém escolher."
            }
            onChange={(teamAccountsAnyRepo) => set({ teamAccountsAnyRepo })}
          />
        )}
        <PolicyRow
          label="As pessoas podem conectar contas de código com token pessoal"
          checked={!policy.personalTokensOff}
          disabled={save.isPending}
          help={
            "Desligado, elas conectam só pelos servidores com aplicação cadastrada em Acesso, autorizando na página do " +
            "servidor. As contas que já usam token continuam, mas ele não pode mais ser trocado por outro. As contas de " +
            "time seguem com token."
          }
          onChange={(on) => set({ personalTokensOff: !on })}
        />
        <PolicyRow
          label={MOVERS}
          checked={!!policy.boardMovers}
          disabled={save.isPending}
          help={
            "Ligado, o dono de um gatilho pode aceitar comandos de qualquer pessoa que mova cartões no quadro que ele " +
            "acompanha, mesmo sem ela estar liberada nele. O agente age com a conta do dono. Cada time pode desligar."
          }
          onChange={(boardMovers) => set({ boardMovers })}
        />
      </SettingsList>
      <OrganizationSharing
        sharing={policy.sharing}
        disabled={save.isPending}
        onChange={(sharing) => set({ sharing })}
      />
      <OrganizationAuthorship
        authorship={policy.authorship}
        disabled={save.isPending}
        onChange={(authorship) => set({ authorship })}
      />
    </DraftForm>
  )
}

function PolicyRow(props: {
  label: string
  checked: boolean
  disabled: boolean
  help: string
  onChange: (on: boolean) => void
}) {
  return <SwitchRow id={useId()} {...props} />
}

function NameRow({ label, value, onChange }: { label: string; value: string; onChange: (name: string) => void }) {
  const id = useId()
  return (
    <SettingRow label={label} htmlFor={id}>
      <Input
        id={id}
        autoComplete="off"
        required
        maxLength={60}
        className="pointer-coarse:h-11"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </SettingRow>
  )
}
