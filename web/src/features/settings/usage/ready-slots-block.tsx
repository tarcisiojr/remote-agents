import { useQuery } from "@tanstack/react-query"
import { CircleCheckIcon, HourglassIcon } from "lucide-react"

import { api, type ReadySlots } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"

const REFRESH_MS = 15_000

/** As vagas prontas do cluster, para quem administra. Com o recurso desligado, nada aparece. */
export function ReadySlotsBlock() {
  const query = useQuery({
    queryKey: queryKeys.readySlots,
    queryFn: () => api.getReadySlots(),
    refetchInterval: REFRESH_MS,
  })
  if (!query.data && !query.isError) return null
  if (query.data?.wanted === 0) return null
  return (
    <SettingsGroupBlock title="Vagas prontas">
      {query.data ? (
        <SlotsStatus {...query.data} />
      ) : (
        <LoadError what="as vagas prontas" error={query.error} onRetry={() => void query.refetch()} />
      )}
    </SettingsGroupBlock>
  )
}

function SlotsStatus({ wanted, ready }: ReadySlots) {
  const Icon = ready >= wanted ? CircleCheckIcon : HourglassIcon
  return (
    <div className="flex max-w-[65ch] flex-col gap-1.5 text-sm">
      <p role="status" className="flex items-start gap-2 tabular-nums">
        <Icon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        {statusText(wanted, ready)}
      </p>
      <p className="text-muted-foreground">
        Cada vaga guarda lugar e discos no cluster para uma sandbox nova começar mais rápido. Vagas não contam no uso
        nem nos limites. A quantidade muda na instalação da plataforma.
      </p>
    </div>
  )
}

function statusText(wanted: number, ready: number): string {
  if (wanted === 1) {
    return ready ? "A vaga está pronta." : "A vaga ainda não está pronta. Até lá, as sandboxes são criadas sem ela."
  }
  if (ready >= wanted) return `As ${wanted} vagas estão prontas.`
  if (ready === 0) {
    return `Nenhuma das ${wanted} vagas está pronta. Até lá, as sandboxes são criadas sem elas.`
  }
  const rest = wanted - ready === 1 ? "Falta preparar a outra." : "As outras são preparadas uma de cada vez."
  return `${ready === 1 ? "1 vaga pronta" : `${ready} vagas prontas`} de ${wanted}. ${rest}`
}
