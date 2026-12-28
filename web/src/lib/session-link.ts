/** Sandbox (e sessão, se informada) que um endereço da interface abre. */
export interface SessionLink {
  sandboxId: string
  name?: string
}

/** Sessão de outra pessoa que um endereço da interface abre, pelo convite. */
export interface SharedLink {
  shareId: string
}

/** Trabalho oferecido à pessoa, que um endereço da interface abre. */
export interface HandoffLink {
  handoffId: string
}

/** Tarefa dividida que um endereço da interface abre. */
export interface SplitLink {
  splitId: string
}

/** Seção das configurações que um endereço da interface abre; pode não existir, ou não ser para a pessoa. */
export interface SettingsLink {
  section: string
}

export type AppLink = SessionLink | SharedLink | HandoffLink | SplitLink | SettingsLink

const PENDING = "remote-agents:link"
const PATTERN = /^#\/sandbox\/([a-z0-9-]{1,64})(?:\/([^/]{1,200}))?$/

const SHARED = /^#\/compartilhada\/([a-z0-9]{1,64})$/
const DIVIDED = /^#\/dividida\/([a-z0-9-]{1,64})$/
const RECEIVED = /^#\/recebida\/([a-z0-9-]{1,64})$/
const SETTINGS = /^#\/configuracoes\/([a-z-]{1,40})$/

export function parseSessionLink(hash: string): AppLink | null {
  const shared = SHARED.exec(hash)
  if (shared) return { shareId: shared[1] }
  const received = RECEIVED.exec(hash)
  if (received) return { handoffId: received[1] }
  const divided = DIVIDED.exec(hash)
  if (divided) return { splitId: divided[1] }
  const settings = SETTINGS.exec(hash)
  if (settings) return { section: settings[1] }
  const match = PATTERN.exec(hash)
  if (!match) return null
  try {
    return { sandboxId: match[1], ...(match[2] && { name: decodeURIComponent(match[2]) }) }
  } catch {
    return null
  }
}

export function sessionHash(link: AppLink): string {
  if ("handoffId" in link) return `#/recebida/${link.handoffId}`
  if ("splitId" in link) return `#/dividida/${link.splitId}`
  if ("shareId" in link) return `#/compartilhada/${link.shareId}`
  // O control plane monta este mesmo endereço (internal/controlplane/screens).
  if ("section" in link) return `#/configuracoes/${link.section}`
  return `#/sandbox/${link.sandboxId}${link.name ? `/${encodeURIComponent(link.name)}` : ""}`
}

/** Guarda o endereço aberto: o login passa por outro site e o perderia. */
export function rememberLink(hash: string, storage: Storage = sessionStorage) {
  if (parseSessionLink(hash)) storage.setItem(PENDING, hash)
}

/** A seção das configurações do endereço guardado, sem gastá-lo. */
export function pendingSettings(storage: Storage = sessionStorage): string | null {
  const link = parseSessionLink(storage.getItem(PENDING) ?? "")
  return link && "section" in link ? link.section : null
}

/** Devolve o endereço guardado, uma vez só. */
export function takeLink(storage: Storage = sessionStorage): AppLink | null {
  const hash = storage.getItem(PENDING)
  storage.removeItem(PENDING)
  return hash ? parseSessionLink(hash) : null
}
