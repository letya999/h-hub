package v1

type FormProgressReq struct {
	Binding  ConnectorBinding
	Retry    bool
	Revision int64
}

type ConnectorAttemptProgress struct {
	State, NextActor    string
	Revision, ExpiresAt int64
}

func (a ConnectorAttemptProgress) Activation(connectorState string) string {
	switch {
	case connectorState == "pending" && a.State == "failed":
		return "launch-failed"
	case connectorState == "live" && a.State != "ready":
		return "pending"
	default:
		return connectorState
	}
}
