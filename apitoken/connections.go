package apitoken

import (
	"context"
	"fmt"
	"slices"
)

// endConnections ends the connections as well as the tokens: a
// connection's refresh token would otherwise mint a new one.
func (store *Store) endConnections(
	ctx context.Context, subject string, agent AgentName,
) error {
	if store.cfg.End == nil {
		return nil
	}
	if err := store.cfg.End(ctx, subject, agent); err != nil {
		return fmt.Errorf("rastrillo/apitoken: ending connections: %w", err)
	}
	return nil
}

// connectedAgents adds to agents those holding subject's live OAuth
// connections, which List leaves out, so a person whose only agents
// connected by OAuth can still revoke them.
func (store *Store) connectedAgents(
	ctx context.Context, subject string, agents []string,
) ([]string, error) {
	if store.cfg.Connected == nil {
		return agents, nil
	}
	connected, err := store.cfg.Connected(ctx, subject)
	if err != nil {
		return agents, fmt.Errorf("rastrillo/apitoken: connections: %w", err)
	}
	for _, agent := range connected {
		if !slices.Contains(agents, agent) {
			agents = append(agents, agent)
		}
	}
	return agents, nil
}
