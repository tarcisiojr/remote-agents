import type { ReactNode, Ref } from "react"

import { SettingsGroupBlock } from "../settings-section"

/** Uma parte do time aberto: título, para que serve e a ação que cria algo nela. */
export function TeamGroup({
  id,
  title,
  about,
  action,
  headingRef,
  children,
}: {
  id: string
  title: string
  about?: ReactNode
  action?: ReactNode
  headingRef?: Ref<HTMLHeadingElement>
  children: ReactNode
}) {
  return (
    <section aria-labelledby={id}>
      <SettingsGroupBlock id={id} title={title} action={action} headingRef={headingRef}>
        {about && (
          <div className="flex max-w-[65ch] flex-col gap-1 text-sm text-pretty text-muted-foreground">{about}</div>
        )}
        {children}
      </SettingsGroupBlock>
    </section>
  )
}
