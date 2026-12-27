import type { ReactNode } from "react"

import { OptionSelect } from "@/components/option-select"
import type { DurationOption } from "./limits"
import { helpId, SettingRow } from "./settings-list"

interface DurationFieldProps {
  id: string
  label: string
  value: number
  onChange: (value: number) => void
  options: DurationOption[]
  disabled?: boolean
  /** O que muda na prática. */
  children: ReactNode
}

/** Um prazo entre os oferecidos. */
export function DurationField({ id, label, value, onChange, options, disabled, children }: DurationFieldProps) {
  return (
    <SettingRow label={label} htmlFor={id} help={children}>
      <OptionSelect
        id={id}
        describedBy={helpId(id)}
        options={options}
        disabled={disabled}
        value={String(value)}
        onChange={(v) => onChange(Number(v))}
      />
    </SettingRow>
  )
}
