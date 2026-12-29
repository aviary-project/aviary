package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"
)

// show writes value in the output format: as a table of the rows under the
// columns, or as JSON or YAML with the API's fields.
func (o *options) show(out io.Writer, value any, columns []string, rows [][]string) error {
	switch o.output {
	case "json":
		encoded, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s\n", encoded)
		return err
	case "yaml":
		encoded, err := yaml.Marshal(value)
		if err != nil {
			return err
		}
		_, err = out.Write(encoded)
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, strings.Join(columns, "\t"))
	for _, row := range rows {
		fmt.Fprintln(table, strings.Join(row, "\t"))
	}
	return table.Flush()
}

// showOnce writes what the API tells only now. In place of a table it writes the secret
// alone, for a file or a variable to take, and the note next to it.
func (o *options) showOnce(command *cobra.Command, value any, secret, note string) error {
	if o.output != "table" {
		return o.show(command.OutOrStdout(), value, nil, nil)
	}
	fmt.Fprintln(command.ErrOrStderr(), note)
	_, err := fmt.Fprintln(command.OutOrStdout(), secret)
	return err
}

// readFile returns the contents of the file at path, or of the standard input
// if path is "-".
func readFile(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}

// decodeFile reads a resource from the file at path, in YAML or JSON with the
// API's fields. A field that the resource does not have is an error.
func decodeFile(path string, into any) error {
	content, err := readFile(path)
	if err != nil {
		return err
	}
	if err := yaml.UnmarshalStrict(content, into); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

// yesOrNone returns "yes", or "-" if it is not so.
func yesOrNone(so bool) string {
	if so {
		return "yes"
	}
	return "-"
}

// orNone returns value, or "-" if it is empty.
func orNone(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
