package main

import (
	"fmt"
	"os"
)

var (
	version = "1.0.0"
	commit  = "local"
)

func main() {
	if len(os.Args) < 2 {
		if err := runServe(nil); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var err error
	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "serve":
		err = runServe(args)
	case "migrate":
		err = runMigrate(args)
	case "export":
		err = runExport(args)
	case "import":
		err = runImport(args)
	case "admin":
		err = runAdmin(args)
	case "release":
		err = runRelease(args)
	case "node-config":
		err = runNodeConfig(args)
	case "version", "-v", "--version":
		fmt.Printf("yabox %s (%s)\n", version, commit)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		// Allow `yabox -c config.yaml` shorthand to launch serve directly.
		if len(cmd) > 0 && cmd[0] == '-' {
			err = runServe(os.Args[1:])
		} else {
			fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
			printUsage()
			os.Exit(2)
		}
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Usage: yabox <command> [flags]

Commands:
  serve         Start the HTTP, WebSocket, worker pool, and cron scheduler server
  admin         Manage administrator accounts (create | reset-password | show-path)
  release       Publish client releases and configure remote config.json
                (publish | set-config | list)
  migrate       Inspect, upgrade, repair, or import Xboard/V2Board databases
                (check | upgrade | import | fix-email | fix-reset)
  export        Export a portable .jsonl.gz snapshot archive
  import        Import a portable .jsonl.gz snapshot archive
  node-config   Generate V2bX, XrayR, or Edge-Agent node/fleet configuration
  version       Print build version`)
}
