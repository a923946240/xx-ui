package job

import "github.com/a923946240/xx-ui/v3/internal/web/service"

type AuditJob struct{}

func (*AuditJob) Run() { service.PollAudit() }
