import { useRef, type ComponentProps, type ReactElement } from "react"

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { leaveDrafts } from "./leave-drafts"

/**
 * Um popover com um formulário dentro. Esc, o clique fora e o botão que o abriu
 * perguntam antes de fechá-lo, se o `FormGuard` do formulário tem mudança.
 */
export function DraftPopover({
  open,
  onOpenChange,
  trigger,
  ...content
}: Omit<ComponentProps<typeof PopoverContent>, "ref"> & {
  open: boolean
  onOpenChange: (open: boolean) => void
  trigger: ReactElement
}) {
  const popup = useRef<HTMLDivElement>(null)
  return (
    <Popover
      open={open}
      onOpenChange={(to) =>
        to ? onOpenChange(true) : leaveDrafts(() => onOpenChange(false), { within: popup.current })
      }
    >
      <PopoverTrigger render={trigger} />
      <PopoverContent ref={popup} {...content} />
    </Popover>
  )
}
