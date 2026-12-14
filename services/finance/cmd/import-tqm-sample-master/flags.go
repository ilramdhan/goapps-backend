package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const (
	cmdName   = "import-tqm-sample-master"
	actorName = "import-tqm-sample-master"
)

type options struct {
	apply       bool
	proposalCSV string
	loadMapping string
}

func parseFlagsTo(args []string, usage io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.BoolVar(&o.apply, "apply", false, "write to the finance DB (default: dry-run report only)")
	fs.StringVar(&o.proposalCSV, "proposal-csv", "", "write the lookup proposal CSV to this path (reads Oracle only)")
	fs.StringVar(&o.loadMapping, "load-mapping", "", "TQM-approved proposal CSV to load into tqm_sample_lookup (rows with approved != Y are refused)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, werr := fmt.Fprintf(usage, "Usage of %s (see README.md):\n", cmdName); werr != nil {
				return o, errors.Join(err, werr)
			}
			fs.SetOutput(usage)
			fs.PrintDefaults()
		}
		return o, err
	}
	if o.loadMapping != "" && o.proposalCSV != "" {
		return o, errors.New("--load-mapping and --proposal-csv are mutually exclusive")
	}
	return o, nil
}
