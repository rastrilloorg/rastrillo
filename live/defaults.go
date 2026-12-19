package live

import "time"

// withDefaults fills each zero field with the default its comment
// gives.
func (cfg Config) withDefaults() Config {
	if cfg.MaxStreams == 0 {
		cfg.MaxStreams = 1000
	}
	if cfg.MaxStreamsPerViewer == 0 {
		// At most half the hub, so on a small hub too one viewer leaves
		// room for another. A value the app sets is its own choice.
		cfg.MaxStreamsPerViewer = min(32, max(1, cfg.MaxStreams/2))
	}
	if cfg.Viewer == nil {
		cfg.Viewer = defaultViewer()
	}
	if cfg.Lifetime == 0 {
		cfg.Lifetime = 5 * time.Minute
	}
	if cfg.Heartbeat == 0 {
		cfg.Heartbeat = 15 * time.Second
	}
	if cfg.WriteDeadline == 0 {
		cfg.WriteDeadline = 5 * time.Second
	}
	return cfg
}
