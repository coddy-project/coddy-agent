package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
)

func loadUpdateValidationConfig(cli config.CLIPaths, paths config.Paths) (*config.Config, error) {
	cfg, _, err := config.LoadReadOnly(cli)
	if errors.Is(err, os.ErrNotExist) && strings.TrimSpace(cli.Config) == "" {
		// Match a normal start with no config, except when an OIDC recovery
		// marker makes starting without the primary unsafe.
		if _, markerErr := os.Lstat(paths.ConfigPath + ".oidc-recovery"); errors.Is(markerErr, os.ErrNotExist) {
			return config.ParseConfigYAML(nil, paths)
		}
	}
	return cfg, err
}

// validateUpdateListeners checks only TCP bindability. Hold the sockets together
// to catch overlapping binds, and never accept connections or start subsystems.
func validateUpdateListeners(cfg *config.Config, enabled []serve.Subsystem) (retErr error) {
	var listeners []net.Listener
	defer func() {
		for _, listener := range listeners {
			retErr = errors.Join(retErr, listener.Close())
		}
	}()
	for _, sub := range enabled {
		var addresses []string
		switch sub.Kind {
		case serve.KindHTTP, serve.KindSwarm, serve.KindPreviewPublish, serve.KindMetrics, serve.KindDesktop, serve.KindGatewayExtensions:
			address := sub.Address
			if address == nil {
				address = sub.RestartKey
			}
			if address != nil {
				addresses = strings.Split(address(cfg), ", ")
			}
		}
		for _, addr := range addresses {
			if addr == "" {
				continue
			}
			listener, err := net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("validate %s listener: %w", sub.Kind, err)
			}
			listeners = append(listeners, listener)
		}
	}
	return nil
}
