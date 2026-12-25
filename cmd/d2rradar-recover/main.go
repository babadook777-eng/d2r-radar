// Command d2rradar-recover performs offline, read-only AOB/RVA recovery of a
// candidate d2rradar runtime profile from a PE32+ D2R.exe file and an offset catalog.
// It never writes to any game process, never modifies inputs, never auto-applies
// candidates, and never treats AOB matches as semantic verification.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"d2rradar/internal/recovery"
)

const maxExeBytes = 1 << 30 // 1 GiB file size guard before reading into memory

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("d2rradar-recover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	exePath := fs.String("exe", "", "Path to offline D2R.exe (read-only, required)")
	profPath := fs.String("profile", "", "Path to base runtime profile JSON (read-only, required)")
	catPath := fs.String("catalog", "", "Path to offset catalog JSON with AOB patterns (read-only, required)")
	outPath := fs.String("out", "", "Path for NEW candidate runtime profile JSON (required)")
	repPath := fs.String("report", "", "Path for machine-readable recovery report JSON (required)")
	force := fs.Bool("force", false, "Allow overwriting existing -out/-report files (inputs are NEVER overwritten)")
	maxHits := fs.Int("max-hits", 32, "Maximum hit RVAs stored per pattern in the report (1..4096)")
	var sections stringList
	fs.Var(&sections, "section", "Section name to scan (repeatable or comma-separated; default: all executable sections)")

	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *exePath == "" || *profPath == "" || *catPath == "" || *outPath == "" || *repPath == "" {
		fmt.Fprintln(stderr, "error: -exe, -profile, -catalog, -out and -report are all required (see docs/RECOVERY.md)")
		fs.Usage()
		return 1
	}
	if *maxHits < 1 || *maxHits > 4096 {
		fmt.Fprintln(stderr, "error: -max-hits must be in 1..4096")
		return 1
	}

	inputs := []string{*exePath, *profPath, *catPath}
	outputs := []string{*outPath, *repPath}

	// Refuse input paths for any output (even with -force) and out == report.
	if pathsEqual(outputs[0], outputs[1]) {
		fmt.Fprintln(stderr, "error: -out and -report must refer to different files")
		return 1
	}
	for _, out := range outputs {
		for _, in := range inputs {
			if pathsEqual(out, in) {
				fmt.Fprintf(stderr, "error: refusing output %q because it refers to an input file (%q)\n", out, in)
				return 1
			}
		}
	}
	// Check existing outputs before running recovery.
	if !*force {
		for _, out := range outputs {
			if _, err := os.Lstat(out); err == nil {
				fmt.Fprintf(stderr, "error: output %q already exists (pass -force to overwrite outputs; inputs are never overwritten)\n", out)
				return 1
			} else if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(stderr, "error: stat output %q: %v\n", out, err)
				return 1
			}
		}
	}

	// Bounded read of inputs.
	for _, in := range inputs {
		if st, err := os.Stat(in); err != nil {
			fmt.Fprintf(stderr, "error: stat input %q: %v\n", in, err)
			return 1
		} else if st.IsDir() {
			fmt.Fprintf(stderr, "error: input %q is a directory\n", in)
			return 1
		} else if in == *exePath && st.Size() > maxExeBytes {
			fmt.Fprintf(stderr, "error: -exe file size %d exceeds 1 GiB safety limit\n", st.Size())
			return 1
		}
	}
	exeData, err := os.ReadFile(*exePath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read -exe: %v\n", err)
		return 1
	}
	profData, err := os.ReadFile(*profPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read -profile: %v\n", err)
		return 1
	}
	catData, err := os.ReadFile(*catPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read -catalog: %v\n", err)
		return 1
	}

	rep, candBytes, recErr := recovery.Recover(exeData, profData, catData, recovery.Options{
		Sections: sections, MaxHitSamples: *maxHits,
	})

	if rep != nil {
		repBytes, merr := json.MarshalIndent(rep, "", "  ")
		if merr == nil {
			repBytes = append(repBytes, '\n')
			if werr := writeOutput(*repPath, repBytes, *force, inputs); werr != nil {
				fmt.Fprintf(stderr, "error: write -report: %v\n", werr)
				return 1
			}
		} else {
			fmt.Fprintf(stderr, "error: marshal report: %v\n", merr)
			return 1
		}
	}

	if recErr != nil {
		fmt.Fprintf(stderr, "error: %v\n", recErr)
		return 1
	}
	if len(candBytes) == 0 {
		fmt.Fprintln(stderr, "error: recovery produced no candidate output")
		return 1
	}
	if werr := writeOutput(*outPath, candBytes, *force, inputs); werr != nil {
		fmt.Fprintf(stderr, "error: write -out: %v\n", werr)
		return 1
	}

	fmt.Fprintf(stderr,
		"wrote candidate %s and report %s (applied=%d unresolved=%d schemaValid=%v). AOB is NOT semantic/live verification; review before use.\n",
		*outPath, *repPath, len(rep.Candidate.AppliedGlobals), len(rep.Candidate.UnresolvedGlobals), rep.Candidate.SchemaValid)
	if !rep.Candidate.Complete {
		return 2
	}
	return 0
}

func writeOutput(path string, data []byte, force bool, protectedInputs []string) error {
	// Re-check right before opening so symlinks created during the run cannot target inputs.
	for _, in := range protectedInputs {
		if pathsEqual(path, in) {
			return fmt.Errorf("refusing to write over input file %q", in)
		}
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return fmt.Errorf("output path %q is a directory", path)
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if !force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func pathsEqual(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil && strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB)) {
		return true
	}
	// Catch hardlinks, symlinks, and 8.3 short-path aliases where the file exists.
	sa, errSA := os.Stat(a)
	sb, errSB := os.Stat(b)
	if errSA == nil && errSB == nil && os.SameFile(sa, sb) {
		return true
	}
	ra, errRA := filepath.EvalSymlinks(a)
	rb, errRB := filepath.EvalSymlinks(b)
	if errRA == nil && errRB == nil && strings.EqualFold(filepath.Clean(ra), filepath.Clean(rb)) {
		return true
	}
	return false
}
