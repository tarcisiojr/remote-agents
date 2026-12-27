import type { ReactNode } from "react"

import { Input } from "@/components/ui/input"
import { cn } from "@/lib/utils"
import { helpId, SettingRow } from "./settings-list"

interface CountInputProps {
  id: string
  /** NaN é o campo vazio: não vale como número nenhum, nem zero. */
  value: number
  onChange: (value: number) => void
  /** Com 0, o zero tem sentido próprio, explicado no texto. */
  min?: number
  max: number
  describedBy?: string
  disabled?: boolean
  className?: string
}

/** Um número inteiro. O que não é um fica como a pessoa escreveu, e quem usa confere antes de salvar. */
export function CountInput({ id, value, onChange, min = 1, max, describedBy, disabled, className }: CountInputProps) {
  return (
    <Input
      id={id}
      type="number"
      inputMode="numeric"
      required
      min={min}
      max={max}
      aria-describedby={describedBy}
      disabled={disabled}
      className={cn("max-w-28 tabular-nums pointer-coarse:h-11", className)}
      value={Number.isNaN(value) ? "" : String(value)}
      onChange={(e) => onChange(e.target.value === "" ? NaN : Number(e.target.value))}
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
