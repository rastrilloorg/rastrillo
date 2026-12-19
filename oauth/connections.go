package oauth

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"amadan.net/rastrillo/rastrillo/apitoken"
)

// Connections lists subject's live connections, newest first, for the
// app to show beside its tokens.
func (server *Server) Connections(
	ctx context.Context, subject string,
) ([]Connection, error) {
	return server.cfg.Store.ConnectionsOf(ctx, subject, server.cfg.Now())
}

// End ends one of subject's connections and its tokens. Another
// person's connection, or an unknown one, is ErrNotFound.
func (server *Server) End(ctx context.Context, subject, id string) error {
	connection, err := server.cfg.Store.Connection(ctx, id)
	if err != nil {
		return err
	}
	if connection.Subject != subject {
		return ErrNotFound
	}
	return server.end(ctx, id)
}

// end ends the connection before its tokens, so a failure between the
// two leaves no token working: Grant refuses an ended connection's.
func (server *Server) end(ctx context.Context, id string) error {
	err := server.cfg.Store.EndConnection(ctx, id, server.cfg.Now())
	if err != nil {
		return err
	}
	return server.cfg.Tokens.RevokeConnection(ctx, id)
}

// EndAgent ends subject's live connections held by agent, or all of
// them for apitoken.AllAgents, for apitoken.Config.End. It reads this store,
// not the tokens, so a connection approved but not yet exchanged for
// its first token ends too. It tries every one, so one that fails
// cannot keep the rest alive, and joins the failures.
func (server *Server) EndAgent(
	ctx context.Context, subject string, agent apitoken.AgentName,
) error {
	connections, err := server.Connections(ctx, subject)
	if err != nil {
		return err
	}
	var failures []error
	for _, connection := range connections {
		if agent != apitoken.AllAgents && agentOf(connection) != agent {
			continue
		}
		if err := server.end(ctx, connection.ID); err != nil {
			failures = append(failures,
				fmt.Errorf("oauth: ending %s: %w", connection.ID, err))
		}
	}
	return errors.Join(failures...)
}

// ConnectedAgents names the agents holding subject's live connections,
// once each, for apitoken.Config.Connected: the token page offers to
// revoke them although it lists no token of theirs.
func (server *Server) ConnectedAgents(
	ctx context.Context, subject string,
) ([]string, error) {
	connections, err := server.Connections(ctx, subject)
	if err != nil {
		return nil, err
	}
	var agents []string
	for _, connection := range connections {
		agent := string(agentOf(connection))
		if !slices.Contains(agents, agent) {
			agents = append(agents, agent)
		}
	}
	return agents, nil
}

// agentOf is the agent name a connection's tokens carry, so revoking
// that agent on the token page finds the connection.
func agentOf(connection Connection) apitoken.AgentName {
	agent, ok := apitoken.ValidAgentName(connection.ClientName)
	if !ok {
		return "Agent"
	}
	return apitoken.AgentName(agent)
}
