package controlplane

// AuditCatalog são as ações de detalhe aberto e as de detalhe fechado.
func AuditCatalog() (open, closed []string) { return openDetails, closedDetails }

// StagesKept é quantas etapas s ainda guarda.
func StagesKept(s *Service) int { return len(s.starts.byID) }
