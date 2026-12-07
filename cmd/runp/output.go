package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v2"
)

const (
	outputTable = "table"
	outputJSON  = "json"
)

// newOutputFlag returns the --output flag shared by the commands printing data.
func newOutputFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "output", Aliases: []string{"o"}, Value: outputTable, Usage: `Output format: table or json (printed on stdout; messages go to stderr)`}
}

// outputFormat returns the --output value, or an argument error when it is
// not supported.
func outputFormat(c *cli.Context) (string, error) {
	switch f := strings.ToLower(c.String("output")); f {
	case "", outputTable:
		return outputTable, nil
	case outputJSON:
		return outputJSON, nil
	default:
		return "", exitErrorf(exitCodeArg, "Unsupported output format %q\n  → Use --output table or --output json", f)
	}
}

// printJSON writes v as indented JSON to stdout.
func printJSON(v interface{}) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// printTable writes rows under headers, with columns aligned and a separator
// as wide as the table. The last column is not padded.
func printTable(w io.Writer, headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	line := func(cells []string) string {
		var b strings.Builder
		for i, cell := range cells {
			if i == len(cells)-1 {
				b.WriteString(cell)
				break
			}
			fmt.Fprintf(&b, "%-*s  ", widths[i], cell)
		}
		return strings.TrimRight(b.String(), " ")
	}
	total := 0
	for i, wd := range widths {
		total += wd
		if i < len(widths)-1 {
			total += 2
		}
	}
	fmt.Fprintln(w, line(headers))
	fmt.Fprintln(w, strings.Repeat("-", total))
	for _, row := range rows {
		fmt.Fprintln(w, line(row))
	}
}
