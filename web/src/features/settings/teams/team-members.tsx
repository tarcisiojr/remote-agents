import { useId, useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { PlusIcon, UserMinusIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Team, type TeamMember, type TeamRole } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { TEAM_ROLES } from "./team-roles"
import { useRefreshTeams } from "./use-refresh-teams"
import { SettingsList } from "../settings-list"
import { TeamGroup } from "./team-group"

/** Quem está no time; quem cuida dele inclui, tira e muda o papel. */
export function TeamMembers({ team }: { team: Team }) {
  const manages = allows(team, "team:members")
  const [adding, setAdding] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  const close = () => {
    setAdding(false)
    setClosed(true)
  }
  const members = useQuery({ queryKey: queryKeys.teamMembers(team.id), queryFn: () => api.listTeamMembers(team.id) })
  return (
    <TeamGroup
      id={`${team.id}-members`}
      title="Pessoas"
      action={
        manages &&
        members.data &&
        !adding && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            autoFocus={closed}
            onClick={() => setAdding(true)}
          >
            <PlusIcon data-icon="inline-start" />
            Incluir pessoa
          </Button>
        )
      }
    >
      {adding && <AddMemberForm team={team} onClose={close} />}
      {members.isError && <LoadError what="os membros" error={members.error} onRetry={() => void members.refetch()} />}
      {members.isPending && <Skeleton className="h-16 w-full" />}
      {members.data?.length === 0 && !adding && <p className="text-sm text-muted-foreground">Ninguém ainda.</p>}
      {!!members.data?.length && (
        <SettingsList aria-label={`Membros de ${team.name}`}>
          {members.data.map((m) => (
            <MemberRow key={m.userId} team={team} member={m} manages={manages} />
          ))}
        </SettingsList>
      )}
      {manages && members.data?.some((m) => m.fixed) && (
        <p className="max-w-[65ch] text-xs text-muted-foreground">
          Quem está aqui pelo grupo do provedor de login muda de papel ou sai do time pelo grupo, e não por esta tela.
        </p>
      )}
    </TeamGroup>
  )
}

function MemberRow({ team, member, manages }: { team: Team; member: TeamMember; manages: boolean }) {
  const isMe = useMe().id === member.userId
  const refresh = useRefreshTeams()
  const name = member.name || member.email
  const roleId = useId()
  const change = useMutation({
    mutationFn: (role: TeamRole) => api.setTeamMember(team.id, member.userId, role),
    onSuccess: refresh,
    onError: toastError("Não foi possível mudar o papel"),
  })
  const remove = useMutation({
    mutationFn: () => api.removeTeamMember(team.id, member.userId),
    onSuccess: refresh,
    onError: toastError("Não foi possível tirar a pessoa do time"),
  })
  return (
    <li className="flex min-h-11 items-center gap-3 py-1.5">
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-center gap-2 text-sm">
          <span className="truncate">{name}</span>
          {isMe && <span className="shrink-0 text-xs text-muted-foreground">você</span>}
          {member.fromGroup && !member.via?.length && (
            <span className="shrink-0 text-xs text-muted-foreground">
              {member.fixed ? "pelo grupo" : "pelo grupo, sem confirmação"}
            </span>
          )}
        </span>
        <span className="truncate text-xs text-muted-foreground">{member.email}</span>
        {!!member.via?.length && (
          <span className="text-xs wrap-anywhere text-muted-foreground">
            {member.via.length === 1 ? "pelo grupo " : "pelos grupos "}
            <span className="font-mono">{member.via.join(", ")}</span>
          </span>
        )}
      </div>
      {manages && !member.fixed ? (
        <>
          <div className="w-32 shrink-0">
            <label htmlFor={roleId} className="sr-only">
              Papel de {name} no time
            </label>
            <OptionSelect
              id={roleId}
              options={TEAM_ROLES}
              value={member.role}
              onChange={(role) => role !== member.role && change.mutate(role as TeamRole)}
            />
          </div>
          <ConfirmDeleteButton
            label={`Tirar ${name} do time`}
            title={isMe ? `Sair do time ${team.name}?` : `Tirar ${name} do time ${team.name}?`}
            description={
              isMe
                ? "Você deixa de ver o que é do time. O que é seu e estava nele volta a ser só seu."
                : "A pessoa deixa de ver o que é do time. O que é dela e estava nele volta a ser só dela."
            }
            confirmLabel={isMe ? "Sair do time" : "Tirar do time"}
            icon={<UserMinusIcon />}
            className=""
            disabled={change.isPending || remove.isPending}
            onConfirm={() => remove.mutate()}
          />
        </>
      ) : (
        <span className="shrink-0 text-xs text-muted-foreground">
          {TEAM_ROLES.find((r) => r.value === member.role)?.label}
        </span>
      )}
    </li>
  )
}

function AddMemberForm({ team, onClose }: { team: Team; onClose: () => void }) {
  const refresh = useRefreshTeams()
  const id = useId()
  const [email, setEmail] = useState("")
  const [role, setRole] = useState<TeamRole>("member")
  const add = useMutation({
    mutationFn: () => api.addTeamMember(team.id, email.trim(), role),
    onSuccess: async () => {
      await refresh()
      onClose()
    },
    onError: toastError("Não foi possível incluir a pessoa"),
  })
  const ready = email.includes("@") && !add.isPending
  return (
    <form
      className="flex max-w-xl flex-col gap-3 pb-3"
      aria-label={`Incluir pessoa em ${team.name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) add.mutate()
      }}
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
        <Field className="min-w-0 flex-1">
          <FieldLabel htmlFor={`${id}-email`}>E-mail</FieldLabel>
          <Input
            id={`${id}-email`}
            type="email"
            autoFocus
            autoComplete="off"
            autoCapitalize="none"
            className="pointer-coarse:h-11"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </Field>
        <Field className="sm:w-36">
          <FieldLabel htmlFor={`${id}-role`}>Papel no time</FieldLabel>
          <OptionSelect id={`${id}-role`} options={TEAM_ROLES} value={role} onChange={(v) => setRole(v as TeamRole)} />
        </Field>
      </div>
      <p className="text-xs text-muted-foreground">
        A pessoa já precisa ter entrado na plataforma. Maintainers também cuidam dos membros.
      </p>
      <div className="flex gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready}>
          {add.isPending && <Spinner data-icon="inline-start" />}
          Incluir
        </Button>
        <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
      </div>
    </form>
  )
}
