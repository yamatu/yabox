package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/migrate"
	"yabox/internal/model"
)

func runNodeConfig(args []string) error {
	fs := flag.NewFlagSet("node-config", flag.ContinueOnError)
	var (
		cfgPath     string
		format      string
		mode        string
		nodeID      int64
		machineID   int64
		panelURL    string
		serverToken string
		outFile     string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&format, "format", "v2bx", "target daemon format: v2bx|v2bx-yaml|xrayr|edge|edge-agent|xboard-node")
	fs.StringVar(&mode, "mode", "native", "sync mode: native|bridge")
	fs.Int64Var(&nodeID, "node-id", 0, "specific node ID (omit to generate for all nodes or --machine-id)")
	fs.Int64Var(&machineID, "machine-id", 0, "host machine ID for consolidated fleet config")
	fs.StringVar(&panelURL, "panel-url", "", "override panel base URL (defaults to v2_settings.app_url)")
	fs.StringVar(&serverToken, "server-token", "", "override server_token (defaults to v2_settings.server_token)")
	fs.StringVar(&outFile, "o", "", "optional output file path (defaults to stdout)")
	fs.StringVar(&outFile, "output", "", "optional output file path (defaults to stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()

	ctx := context.Background()
	var content string

	switch {
	case machineID > 0:
		gen, err := migrate.GenerateMachineFleetConfig(ctx, db, machineID, migrate.NodeConfigRequest{
			Format:      format,
			Mode:        mode,
			PanelURL:    panelURL,
			ServerToken: serverToken,
			Config:      cfg,
		})
		if err != nil {
			return err
		}
		content = gen.Content

	case nodeID > 0:
		var srv model.Server
		if err := db.WithContext(ctx).First(&srv, nodeID).Error; err != nil {
			return fmt.Errorf("load node %d: %w", nodeID, err)
		}
		if strings.TrimSpace(serverToken) == "" {
			var st model.Setting
			if db.WithContext(ctx).Where("name = ?", "server_token").First(&st).Error == nil && st.Value != nil {
				serverToken = strings.Trim(strings.TrimSpace(*st.Value), `"`)
			}
		}
		if strings.TrimSpace(panelURL) == "" {
			var st model.Setting
			if db.WithContext(ctx).Where("name = ?", "app_url").First(&st).Error == nil && st.Value != nil {
				panelURL = strings.Trim(strings.TrimSpace(*st.Value), `"`)
			}
		}
		gen, err := migrate.GenerateNodeConfig(migrate.NodeConfigRequest{
			Format:      format,
			Mode:        mode,
			PanelURL:    panelURL,
			ServerToken: serverToken,
			Config:      cfg,
			Node:        &srv,
		})
		if err != nil {
			return err
		}
		content = gen.Content

	default:
		entries, err := migrate.GenerateFleetConfigs(ctx, db, migrate.FleetConfigRequest{
			Format:      format,
			Mode:        mode,
			PanelURL:    panelURL,
			ServerToken: serverToken,
			Config:      cfg,
		})
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return errors.New("no nodes found in database")
		}
		return printJSON(entries)
	}

	if strings.TrimSpace(outFile) != "" {
		if dir := filepath.Dir(outFile); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(outFile, []byte(content), 0o600); err != nil {
			return err
		}
		fmt.Printf("Wrote node configuration to %s\n", outFile)
		return nil
	}

	fmt.Print(content)
	return nil
}
