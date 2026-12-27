// Command tinyboxctl controls a TinyBox service. It never calls lightosctl.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/ca-x/tinybox/internal/client"
)

const usage = `tinyboxctl ps | start|stop|restart NAME | exec NAME COMMAND [ARG ...]
TINYBOX_URL defaults to http://127.0.0.1:8080. Set TINYBOX_TOKEN in the environment.`

func main() {
	code, err := run(context.Background(), os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(125)
	}
	os.Exit(code)
}

func run(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(usage)
		return 0, nil
	}
	address := os.Getenv("TINYBOX_URL")
	if address == "" {
		address = "http://127.0.0.1:8080"
	}
	s, err := client.New(address, os.Getenv("TINYBOX_TOKEN"))
	if err != nil {
		return 0, err
	}
	list, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	if args[0] == "ps" && len(args) == 1 {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATUS\tIMAGE\tARCH\tMEMORY\tID")
		for _, b := range list {
			state := "stopped"
			if b.Running {
				state = "running"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d MiB\t%s\n", b.Name, state, b.Image, b.Architecture, b.Memory, b.ID)
		}
		return 0, w.Flush()
	}
	if len(args) < 2 {
		return 0, errors.New(usage)
	}
	for _, b := range list {
		if args[1] != b.Name {
			continue
		}
		if args[0] == "exec" && len(args) >= 3 {
			out, err := s.Exec(ctx, b, args[2:])
			if err != nil {
				return 0, err
			}
			os.Stdout.Write(out.Stdout)
			os.Stderr.Write(out.Stderr)
			return out.ExitCode, nil
		}
		if len(args) != 2 {
			return 0, errors.New(usage)
		}
		return 0, s.Change(ctx, b, args[0])
	}
	return 0, errors.New("实例不存在")
}
