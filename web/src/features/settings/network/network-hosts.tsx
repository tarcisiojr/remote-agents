import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { PlusIcon, UploadIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { api, type NetworkHost } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsList } from "../settings-list"
import { SettingsGroupBlock } from "../settings-section"
import { useAllowHost, useRemoveHost } from "./use-network"

/** Destinos liberados: os da instalação se desligam, os da tela se removem. */
export function NetworkHosts() {
  const list = useQuery({ queryKey: queryKeys.networkHosts, queryFn: () => api.listNetworkHosts() })
  const [adding, setAdding] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  const close = () => {
    setAdding(false)
    setClosed(true)
  }
  const [filter, setFilter] = useState("")
  const shown = list.data?.filter((h) => h.host.includes(filter.trim().toLowerCase()))
  return (
    <SettingsGroupBlock
      title="Destinos"
      action={
        !adding && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            autoFocus={closed}
            onClick={() => setAdding(true)}
          >
            <PlusIcon data-icon="inline-start" />
            Liberar destino
          </Button>
        )
      }
    >
      {adding && <AllowHostForm onClose={close} />}
      {list.isPending && <Skeleton className="h-32 w-full" />}
      {list.isError && <LoadError what="os destinos" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && list.data.length > 8 && (
        <Input
          aria-label="Filtrar destinos"
          placeholder="Filtrar destinos"
          className="max-w-xl"
          autoCapitalize="none"
          spellCheck={false}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      )}
      {shown?.length === 0 && <p className="text-sm text-muted-foreground">Nenhum destino com esse nome.</p>}
      {!!shown?.length && (
        <SettingsList>
          {shown.map((h) => (
            <HostRow key={h.host} host={h} />
          ))}
        </SettingsList>
      )}
    </SettingsGroupBlock>
  )
}

function AllowHostForm({ onClose }: { onClose: () => void }) {
  const [host, setHost] = useState("")
  const allow = useAllowHost(onClose)
  return (
    <form
      aria-label="Liberar destino"
      className="flex max-w-xl flex-col gap-3 pb-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (host.trim()) allow.mutate(host)
      }}
    >
      <Field>
        <FieldLabel htmlFor="network-host">Domínio ou URL</FieldLabel>
        <Input
          id="network-host"
          autoFocus
          className="font-mono pointer-coarse:h-11"
          placeholder="pypi.org ou *.empresa.com"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={host}
          onChange={(e) => setHost(e.target.value)}
        />
        <FieldDescription>
          Cole uma URL ou um domínio; <span className="font-mono">*.dominio</span> vale para os subdomínios. Qualquer
          destino liberado pode receber dados das sandboxes: prefira os que só servem downloads.
        </FieldDescription>
      </Field>
      <div className="flex gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!host.trim() || allow.isPending}>
          {allow.isPending && <Spinner data-icon="inline-start" />}
          Liberar
        </Button>
        <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
      </div>
    </form>
  )
}

function HostRow({ host }: { host: NetworkHost }) {
  return (
    <li className="flex items-center gap-3 py-1.5">
      <div className="flex min-w-0 flex-col">
        <span className={cn("truncate font-mono text-sm", !host.allowed && "text-muted-foreground line-through")}>
          {host.host}
        </span>
        <span className="text-xs text-muted-foreground">{origin(host)}</span>
      </div>
      {host.acceptsUploads && host.allowed && (
        <Badge
          variant="outline"
          className="shrink-0 text-muted-foreground"
          title="Aceita envio de arquivos de qualquer pessoa"
        >
          <UploadIcon data-icon="inline-start" />
          aceita envio
        </Badge>
      )}
      <div className="ml-auto flex shrink-0 items-center">
        {host.source === "admin" ? <RemoveHost host={host.host} /> : <InstallationToggle host={host} />}
      </div>
    </li>
  )
}

function origin(host: NetworkHost): string {
  if (host.source === "admin") {
    const when = host.createdAt ? `, ${formatRelative(new Date(host.createdAt), new Date())}` : ""
    return `Liberado por ${host.createdBy || "um administrador"}${when}`
  }
  const from = host.source === "agent" ? "De um agente homologado" : "Da instalação"
  return host.allowed ? from : `${from}, desligado`
}

function InstallationToggle({ host }: { host: NetworkHost }) {
  const allow = useAllowHost()
  const remove = useRemoveHost(() =>
    toast.success(`${host.host} desligado`, { description: "As sandboxes deixam de alcançá-lo em até 15 segundos." })
  )
  const pending = allow.isPending || remove.isPending
  return (
    <Switch
      aria-label={`Permitir ${host.host}`}
      checked={pending ? !host.allowed : host.allowed}
      disabled={pending}
      onCheckedChange={(on) => (on ? allow.mutate(host.host) : remove.mutate(host.host))}
    />
  )
}

function RemoveHost({ host }: { host: string }) {
  const remove = useRemoveHost()
  return (
    <ConfirmDeleteButton
      label={`Remover ${host}`}
      title={`Remover ${host}?`}
      description="As sandboxes deixam de alcançar este destino em até 15 segundos."
      confirmLabel="Remover"
      className=""
      disabled={remove.isPending}
      onConfirm={() => remove.mutate(host)}
    />
  )
}
