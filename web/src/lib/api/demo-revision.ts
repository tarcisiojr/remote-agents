import { ApiError, type Revised } from "./types"

/** Na demonstração, a revisão é o próprio conteúdo. */
export const revisionOf = (saved: object) => JSON.stringify(saved)

/** O que se lê de uma regra, com a revisão dela. */
export const revised = <T extends object>(saved: T): Revised<T> => ({
  ...structuredClone(saved),
  revision: revisionOf(saved),
})

/** O que gravar, se a pessoa viu o que ainda vale; senão, a mesma recusa da plataforma. */
export function unlessChanged<T extends object>(saved: T, { revision, ...next }: Revised<T>): T {
  if (revision && revision !== revisionOf(saved)) {
    throw new ApiError(
      409,
      "revision_changed",
      "Estas opções mudaram desde que você as leu; confira como estão e mude de novo."
    )
  }
  return structuredClone(next) as T
}
