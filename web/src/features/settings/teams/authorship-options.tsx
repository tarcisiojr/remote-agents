import { useId } from "react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { FieldDescription, FieldError, FieldLegend, FieldSet } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import type { Authorship, AuthorshipPart } from "@/lib/api"
import { effectiveAuthorship, labelError } from "@/lib/authorship"
import { helpId, SettingRow, SettingsList, SwitchRow } from "../settings-list"
import { AuthorshipPreview } from "./authorship-preview"

const PARTS: { key: AuthorshipPart; label: string; help: string }[] = [
  {
    key: "commit",
    label: "Nos commits",
    help: "Linhas no fim da mensagem. O autor do commit continua sendo o dono da sandbox. Vale para as sessões que abrirem depois.",
  },
  { key: "mergeRequest", label: "Nos MRs e PRs", help: "Uma linha no fim da descrição." },
  { key: "comment", label: "Nos comentários", help: "Uma linha no fim do que o agente escreve na issue." },
  {
    key: "sessionLink",
    label: "Link da sessão",
    help: "No MR e nos avisos na issue. Só o dono abre a sessão, mas o endereço da plataforma aparece para quem lê o repositório.",
  },
]

const onOff = (on: boolean) => (on ? "ligado" : "desligado")

const INTRO =
  "Diz o que foi feito por um agente, sozinho ou com a pessoa. O que a pessoa faz pela tela não leva nada. Com a conta do time, MRs e commits saem sempre identificados."

/** O que toda a organização mostra no git, e se cada time pode mudar. */
export function OrganizationAuthorship({
  authorship = {},
  disabled,
  onChange,
}: {
  authorship?: Authorship
  disabled: boolean
  onChange: (authorship: Authorship) => void
}) {
  const id = useId()
  const policy = effectiveAuthorship(authorship)
  return (
    <FieldSet>
      <FieldLegend variant="label">Identificação do agente no git</FieldLegend>
      <FieldDescription>{INTRO}</FieldDescription>
      <SettingsList>
        {PARTS.map(({ key, label, help }) => (
          <SwitchRow
            key={key}
            id={`${id}-${key}`}
            label={label}
            help={help}
            checked={policy[key].value}
            disabled={disabled}
            onChange={(on) => onChange({ ...authorship, [key]: on })}
          />
        ))}
        <LabelRow
          value={policy.label.value}
          disabled={disabled}
          onChange={(label) => onChange({ ...authorship, label })}
        />
        <SwitchRow
          id={`${id}-teams`}
          label="Cada time pode mudar"
          help="Desligado, os times seguem o que está aqui."
          checked={policy.teamsChange}
          disabled={disabled}
          onChange={(teamsChange) => onChange({ ...authorship, teamsChange })}
        />
      </SettingsList>
      <AuthorshipPreview policy={policy} />
    </FieldSet>
  )
}

/** O que o time mostra no git: segue a organização ou, se ela deixar, escolhe. */
export function TeamAuthorship({
  organization = {},
  team = {},
  disabled,
  onChange,
}: {
  organization?: Authorship
  team?: Authorship
  disabled: boolean
  onChange: (authorship: Authorship) => void
}) {
  const id = useId()
  const inherited = effectiveAuthorship(organization)
  const policy = effectiveAuthorship(organization, team)
  return (
    <FieldSet>
      <FieldLegend variant="label">Identificação do agente no git</FieldLegend>
      <FieldDescription>
        {policy.teamsChange ? INTRO : "Este time segue a organização, que não deixa cada time mudar."}
      </FieldDescription>
      {policy.teamsChange && (
        <SettingsList>
          {PARTS.map(({ key, label, help }) => (
            <SettingRow key={key} label={label} htmlFor={`${id}-${key}`} help={help}>
              <OptionSelect
                id={`${id}-${key}`}
                describedBy={helpId(`${id}-${key}`)}
                disabled={disabled}
                options={[
                  { value: "inherit", label: `Da organização (${onOff(inherited[key].value)})` },
                  { value: "true", label: "Ligado" },
                  { value: "false", label: "Desligado" },
                ]}
                value={String(team[key] ?? "inherit")}
                onChange={(v) => onChange({ ...team, [key]: v === "inherit" ? undefined : v === "true" })}
              />
            </SettingRow>
          ))}
          <LabelRow
            value={policy.label.value}
            disabled={disabled}
            onChange={(label) => onChange({ ...team, label })}
            onInherit={team.label === undefined ? undefined : () => onChange({ ...team, label: undefined })}
          />
        </SettingsList>
      )}
      <AuthorshipPreview policy={policy} />
    </FieldSet>
  )
}

/** A label dos MRs. onInherit volta a usar a da organização. */
function LabelRow({
  value,
  disabled,
  onChange,
  onInherit,
}: {
  value: string
  disabled: boolean
  onChange: (label: string) => void
  onInherit?: () => void
}) {
  const id = useId()
  const error = labelError(value.trim())
  return (
    <SettingRow
      label="Label nos MRs e PRs"
      htmlFor={id}
      help="Vazia, nenhuma. Se o servidor recusar a label, o MR sai sem ela e o agente é avisado."
    >
      <Input
        id={id}
        autoComplete="off"
        placeholder="Nenhuma"
        aria-invalid={!!error}
        aria-describedby={error ? `${id}-error` : helpId(id)}
        className="pointer-coarse:h-11"
        disabled={disabled}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
      {onInherit && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="-ml-2.5 self-start pointer-coarse:h-11"
          disabled={disabled}
          onClick={onInherit}
        >
          Usar a da organização
        </Button>
      )}
    </SettingRow>
  )
}
