import type { ReactNode, Ref } from "react"

import { SectionIcon } from "./section-icon"
import type { SettingsSectionId } from "./sections"

interface SettingsSectionProps {
  id: SettingsSectionId
  title: string
  description: ReactNode
  children: ReactNode
}

/** Um assunto das configurações: título, explicação curta e conteúdo. */
export function SettingsSection({ id, title, description, children }: SettingsSectionProps) {
  return (
    <section className="flex max-w-4xl flex-col gap-6 px-6 py-5 lg:px-8">
      <div className="flex gap-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
          <SectionIcon section={id} className="size-[18px]" />
        </span>
        <div className="flex max-w-[65ch] flex-col gap-1">
          <h2 className="text-base font-semibold">{title}</h2>
          <p className="text-sm text-muted-foreground">{description}</p>
        </div>
      </div>
      {children}
    </section>
  )
}

/** Parte de um assunto, com título próprio e, se houver, a ação dela. */
export function SettingsGroupBlock({
  id,
  title,
  action,
  headingRef,
  children,
}: {
  /** O id do título, para quem precisa apontar para ele. */
  id?: string
  title: string
  action?: ReactNode
  /** Para o título receber o foco quando some o botão que o tinha. */
  headingRef?: Ref<HTMLHeadingElement>
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-3">
      <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
        <h3
          id={id}
          ref={headingRef}
          tabIndex={headingRef ? -1 : undefined}
          className="text-sm font-semibold outline-none"
        >
          {title}
        </h3>
        {action}
      </div>
      {children}
    </div>
  )
}
