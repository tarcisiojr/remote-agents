import type { ComponentProps, ReactNode } from "react"

import { Switch } from "@/components/ui/switch"
import type { PolicyOrigin } from "@/lib/api"
import { cn } from "@/lib/utils"

// As linhas olham a largura da lista, e não a da janela: ao lado da barra lateral sobra pouco.
const LINES = "@container flex flex-col divide-y divide-border border-y border-border"

/** A lista das Configurações: opções ou itens, um por linha, com a divisória entre eles. */
export function SettingsList({ className, ...props }: ComponentProps<"ul">) {
  return <ul className={cn(LINES, className)} {...props} />
}

/** O que só se lê, em pares de nome e valor, com a mesma divisória. */
export function SettingsFacts({ className, ...props }: ComponentProps<"dl">) {
  return <dl className={cn(LINES, "text-sm", className)} {...props} />
}

/** Um item: o que ele é à esquerda e, à direita, estado, ação principal e, por último, menu ou apagar. */
export function SettingsItem({
  actions,
  below,
  className,
  children,
  ...props
}: ComponentProps<"li"> & {
  actions?: ReactNode
  /** Abaixo da linha, na largura toda. */
  below?: ReactNode
}) {
  return (
    <li className={cn("flex flex-col gap-2 py-2.5", className)} {...props}>
      <div className="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-1.5">
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">{children}</div>
        {actions && <div className="ml-auto flex max-w-full shrink-0 flex-wrap items-center gap-1">{actions}</div>}
      </div>
      {below}
    </li>
  )
}

const ORIGIN: Record<PolicyOrigin, string> = {
  installation: "Padrão da plataforma",
  organization: "Definido pela organização",
  team: "Definido pelo time",
}

/** O id da ajuda de uma opção, para o `aria-describedby` do campo dela. */
export const helpId = (id: string) => `${id}-help`

interface SettingRowProps {
  label: ReactNode
  /** O campo da opção, quando a pessoa pode mudá-la. */
  htmlFor?: string
  help?: ReactNode
  origin?: PolicyOrigin
  note?: ReactNode
  /** O controle é pequeno e fica à direita também no celular, como o interruptor. */
  compact?: boolean
  children: ReactNode
}

/** Uma opção: o que ela faz à esquerda; à direita, o campo que a muda e de quem é o valor. */
export function SettingRow({ label, htmlFor, help, origin, note, compact, children }: SettingRowProps) {
  return (
    <li
      className={cn(
        "flex gap-2 py-3 @xl:flex-row @xl:justify-between @xl:gap-8",
        compact ? "flex-row justify-between gap-4" : "flex-col"
      )}
    >
      <div className="flex max-w-[60ch] min-w-0 flex-col gap-1">
        {htmlFor ? (
          <label htmlFor={htmlFor} className="text-sm font-medium">
            {label}
          </label>
        ) : (
          <p className="text-sm font-medium">{label}</p>
        )}
        {help && (
          <div id={htmlFor && helpId(htmlFor)} className="text-sm text-pretty text-muted-foreground">
            {help}
          </div>
        )}
      </div>
      <div className={cn("flex flex-col gap-1", compact ? "shrink-0 items-end" : "w-full @xl:w-64 @xl:shrink-0")}>
        {children}
        {origin && <p className="text-xs text-muted-foreground">{ORIGIN[origin]}</p>}
        {note && <p className="text-xs text-muted-foreground">{note}</p>}
      </div>
    </li>
  )
}

/** Uma opção que se liga ou desliga. */
export function SwitchRow({
  id,
  label,
  help,
  checked,
  disabled,
  onChange,
}: {
  id: string
  label: ReactNode
  help?: ReactNode
  checked: boolean
  disabled?: boolean
  onChange: (on: boolean) => void
}) {
  return (
    <SettingRow label={label} htmlFor={id} help={help} compact>
      <Switch
        id={id}
        className="mt-0.5"
        aria-describedby={help ? helpId(id) : undefined}
        checked={checked}
        disabled={disabled}
        onCheckedChange={(on) => onChange(on)}
      />
    </SettingRow>
  )
}
