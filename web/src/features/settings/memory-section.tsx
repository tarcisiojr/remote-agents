import { useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ChevronRightIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { useMe } from "@/features/auth/auth-gate"
import { TeamField } from "@/features/teams/team-field"
import { useOrigin } from "@/features/teams/use-teams"
import { api, type Memory } from "@/lib/api"
import { groupMemories } from "@/lib/memory"
import { allows } from "@/lib/permissions"
import { formatRelative } from "@/lib/session-status"
import { validateRepoUrl } from "@/lib/repo-url"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { FormGuard, type FormGuardHandle } from "./draft-guard"
import { noteCopy, type NoteDraft } from "./duplicate/drafts"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { DuplicateButton } from "./duplicate/row-menu"
import { useCopyContext, useDuplicate } from "./duplicate/use-duplicate"
import { leaveDrafts } from "./leave-drafts"
import { LoadError } from "./load-error"
import { SettingsList, SwitchRow } from "./settings-list"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** O que os agentes aprenderam: a pessoa liga, lê, corrige e apaga. */
export function MemorySection() {
  const list = useQuery({ queryKey: queryKeys.memories, queryFn: () => api.listMemories() })
  return (
    <SettingsSection
      id="memory"
      title="Memória"
      description="Os agentes anotam o que aprendem e consultam essas notas nas próximas tarefas. Cada um vê as notas gerais e as do repositório em que trabalha. Só os seus agentes leem as suas notas; as de um time chegam também a quem trabalha nele."
    >
      {list.isPending && <Skeleton className="h-16 w-full" />}
      {list.isError && <LoadError what="a memória" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && (
        <>
          <EnableMemory enabled={list.data.enabled} />
          <Notes notes={list.data.items} enabled={list.data.enabled} />
        </>
      )}
    </SettingsSection>
  )
}

function EnableMemory({ enabled }: { enabled: boolean }) {
  const queryClient = useQueryClient()
  const save = useMutation({
    mutationFn: (on: boolean) => api.setMemoryEnabled(on),
    onSuccess: (_, on) => void toast.success(on ? "Memória ligada" : "Memória desligada"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.memories }),
    onError: toastError("Não foi possível mudar a memória"),
  })
  return (
    <SettingsList>
      <SwitchRow
        id="memory-enabled"
        label="Agentes usam a memória"
        help="Vale para as sessões abertas depois de mudar. Desligar não apaga as notas."
        checked={save.isPending ? save.variables : enabled}
        disabled={save.isPending}
        onChange={(on) => save.mutate(on)}
      />
    </SettingsList>
  )
}

function Notes({ notes, enabled }: { notes: Memory[]; enabled: boolean }) {
  const [creating, setCreating] = useState(false)
  const [query, setQuery] = useState("")
  const copy = useDuplicate<{ id: string; from: string; draft: NoteDraft }>()
  const context = useCopyContext()
  const form = useRef<HTMLDivElement>(null)
  /** As notas em edição: a busca não as tira da tela. */
  const [editing, setEditing] = useState<string[]>([])
  const groups = groupMemories(notes, query, editing)
  return (
    <SettingsGroupBlock
      title="Notas"
      action={
        !creating &&
        !copy.copying && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Nova nota
          </Button>
        )
      }
    >
      <div ref={form} className="contents">
        {creating && <NoteForm onClose={() => setCreating(false)} />}
        {copy.copying && (
          <DuplicateForm
            key={copy.copying.id}
            from={copy.copying.from}
            note="Mude o repositório ou quem vê, se for o caso."
            focus="note-title-new"
            onCancel={copy.close}
          >
            <NoteForm copy={copy.copying} onClose={copy.close} />
          </DuplicateForm>
        )}
      </div>
      {notes.length === 0 && !creating && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {enabled
            ? "Nenhuma nota ainda. Os agentes gravam as primeiras ao terminar uma tarefa, e você também pode escrever."
            : "Nenhuma nota. Ligue a memória para os agentes começarem a anotar."}
        </p>
      )}
      {notes.length > 0 && (
        <Input
          type="search"
          aria-label="Buscar notas"
          placeholder="Buscar por assunto ou repositório"
          className="max-w-sm pointer-coarse:h-11"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      )}
      {notes.length > 0 && groups.length === 0 && (
        <p className="text-sm text-muted-foreground">Nenhuma nota com essas palavras.</p>
      )}
      {groups.map((g) => (
        <section key={g.repo} className="flex flex-col gap-1 pt-2">
          <h4 className="text-xs font-medium text-muted-foreground">
            {g.repo ? <span className="font-mono break-all">{g.repo}</span> : "Todos os repositórios"}
          </h4>
          <SettingsList>
            {g.notes.map((n) => (
              <NoteRow
                key={n.id}
                note={n}
                editing={editing.includes(n.id)}
                onEditing={(on) => setEditing((ids) => (on ? [...ids, n.id] : ids.filter((id) => id !== n.id)))}
                onDuplicate={(full, from) =>
                  leaveDrafts(
                    () => {
                      setCreating(false)
                      copy.start({ id: n.id, from: n.title, draft: noteCopy(full, notes, context) }, from)
                    },
                    { within: form.current }
                  )
                }
              />
            ))}
          </SettingsList>
        </section>
      ))}
    </SettingsGroupBlock>
  )
}

type OnDuplicateNote = (note: Memory, from: HTMLElement) => void

interface NoteActions {
  editing: boolean
  onEditing: (on: boolean) => void
  onDuplicate: OnDuplicateNote
}

function NoteRow({ note, ...actions }: { note: Memory } & NoteActions) {
  const [open, setOpen] = useState(false)
  const place = useRef<HTMLLIElement>(null)
  const me = useMe()
  const origin = useOrigin()(note)
  return (
    <li ref={place}>
      <Collapsible
        open={open}
        onOpenChange={(to) => {
          if (to) return setOpen(true)
          leaveDrafts(
            () => {
              setOpen(false)
              actions.onEditing(false)
            },
            { within: place.current }
          )
        }}
      >
        <CollapsibleTrigger className="group flex w-full items-start gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="text-sm font-medium break-words">{note.title}</span>
            <span className="text-sm break-words text-muted-foreground">{note.summary}</span>
            {origin && <span className="text-xs text-muted-foreground first-letter:uppercase">{origin}</span>}
          </span>
          <span className="shrink-0 pt-0.5 pr-1 text-xs text-muted-foreground">
            {note.byAgent ? "agente, " : note.ownerId === me.id ? "você, " : ""}
            {formatRelative(new Date(note.updatedAt), new Date())}
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <NoteContent id={note.id} title={note.title} can={note.can} {...actions} />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function NoteContent({
  id,
  title,
  can,
  editing,
  onEditing,
  onDuplicate,
}: {
  id: string
  title: string
  can: string[]
} & NoteActions) {
  const queryClient = useQueryClient()
  const note = useQuery({ queryKey: queryKeys.memory(id), queryFn: () => api.getMemory(id) })
  const remove = useMutation({
    mutationFn: () => api.deleteMemory(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.memories, exact: true }),
    onError: toastError("Não foi possível excluir a nota"),
  })
  return (
    <div className="flex flex-col gap-3 pb-4 pl-6">
      {note.isPending && <Skeleton className="h-16 w-full" />}
      {note.isError && <LoadError what="a nota" error={note.error} onRetry={() => void note.refetch()} />}
      {note.data && editing && <NoteForm note={note.data} onClose={() => onEditing(false)} />}
      {note.data && !editing && (
        <>
          <p className="max-w-[75ch] text-sm break-words whitespace-pre-wrap">{note.data.content}</p>
          <div className="flex items-center gap-1">
            {allows({ can }, "memory:edit") && (
              <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => onEditing(true)}>
                Editar
              </Button>
            )}
            <DuplicateButton text name={title} onDuplicate={(from) => onDuplicate(note.data, from)} />
            {allows({ can }, "memory:delete") && (
              <ConfirmDeleteButton
                label={`Excluir a nota ${title}`}
                title={`Excluir a nota ${title}?`}
                description="Os agentes deixam de vê-la. Não dá para desfazer."
                confirmLabel="Excluir"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate()}
              />
            )}
          </div>
        </>
      )}
    </div>
  )
}

function NoteForm({
  note,
  copy,
  onClose,
}: {
  note?: Memory
  copy?: { from: string; draft: NoteDraft }
  onClose: () => void
}) {
  const from = note ?? copy?.draft
  const queryClient = useQueryClient()
  const [title, setTitle] = useState(from?.title ?? "")
  const [summary, setSummary] = useState(from?.summary ?? "")
  const [content, setContent] = useState(from?.content ?? "")
  const [repoUrl, setRepoUrl] = useState(copy?.draft.repoUrl ?? "")
  const [teamId, setTeamId] = useState(copy?.draft.teamId ?? "")
  const repoError = validateRepoUrl(repoUrl.trim())
  const complete = title.trim() && summary.trim() && content.trim() && !repoError
  const id = note?.id ?? "new"
  const guard = useRef<FormGuardHandle>(null)
  const save = useMutation({
    mutationFn: () => {
      const text = { title: title.trim(), summary: summary.trim(), content: content.trim() }
      return note
        ? api.updateMemory(note.id, text)
        : api.createMemory({ ...text, repoUrl: repoUrl.trim(), teamId: teamId || undefined })
    },
    onSuccess: async () => {
      guard.current?.release()
      await queryClient.invalidateQueries({ queryKey: queryKeys.memories })
      onClose()
    },
    onError: toastError("Não foi possível salvar a nota"),
  })
  return (
    <form
      className="max-w-xl"
      aria-label={note ? `Editar ${note.title}` : copy ? `Duplicar ${copy.from}` : "Nova nota"}
      onSubmit={(e) => {
        e.preventDefault()
        if (complete) save.mutate()
      }}
    >
      <FormGuard ref={guard} value={[title, summary, content, repoUrl, teamId]} long={[summary, content].join("\n")} />
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor={`note-title-${id}`}>Título</FieldLabel>
          <Input
            id={`note-title-${id}`}
            autoFocus
            maxLength={80}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor={`note-summary-${id}`}>Resumo</FieldLabel>
          <Input
            id={`note-summary-${id}`}
            maxLength={200}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
          />
          <FieldDescription>O agente decide pelo título e pelo resumo se vale abrir a nota.</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor={`note-content-${id}`}>Conteúdo</FieldLabel>
          <Textarea
            id={`note-content-${id}`}
            className="min-h-32"
            maxLength={4000}
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
        </Field>
        {!note && (
          <Field data-invalid={repoError ? true : undefined}>
            <FieldLabel htmlFor="note-repo">Repositório (opcional)</FieldLabel>
            <Input
              id="note-repo"
              className="font-mono"
              placeholder="https://github.com/grupo/projeto"
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
              aria-invalid={repoError ? true : undefined}
            />
            {repoError ? (
              <FieldError>{repoError}</FieldError>
            ) : (
              <FieldDescription>Em branco, a nota vale para todos os repositórios.</FieldDescription>
            )}
          </Field>
        )}
        {!note && (
          <TeamField
            id="note-team"
            help="Os agentes leem a nota em todas as sandboxes do time. Não ponha segredos nem dados pessoais."
            risk="Neste time, os maintainers também a editam."
            value={teamId}
            onChange={setTeamId}
          />
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!complete || save.isPending}>
            {note ? "Salvar" : "Criar nota"}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => guard.current?.cancel(onClose)}
          >
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
