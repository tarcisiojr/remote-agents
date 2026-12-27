import type { ReactNode } from "react"

import { Input } from "@/components/ui/input"
import { cn } from "@/lib/utils"
import { helpId, SettingRow } from "./settings-list"

interface CountInputProps {
  id: string
  value: number
  onChange: (value: number) => void
  /** Com 0, o zero tem sentido próprio, explicado no texto. */
  min?: number
  max: number
  describedBy?: string
  className?: string
}

/** Um número inteiro. */
export function CountInput({ id, value, onChange, min = 1, max, describedBy, className }: CountInputProps) {
  return (
    <Input
      id={id}
      type="number"
      inputMode="numeric"
      required
      min={min}
      max={max}
      aria-describedby={describedBy}
      className={cn("max-w-28 tabular-nums pointer-coarse:h-11", className)}
      value={min === 0 ? String(value) : value || ""}
      onChange={(e) => onChange(Math.trunc(Number(e.target.value)))}
    />
  )
}

/** Um limite em número inteiro, com o que muda na prática. */
export function CountField({
  label,
  children,
  ...input
}: Omit<CountInputProps, "describedBy" | "className"> & { label: string; children: ReactNode }) {
  return (
    <SettingRow label={label} htmlFor={input.id} help={children}>
      <CountInput {...input} describedBy={helpId(input.id)} />
    </SettingRow>
  )
}
