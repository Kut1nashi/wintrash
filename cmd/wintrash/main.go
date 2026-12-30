package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Kut1nashi/wintrash/internal/recbin"
	"github.com/Kut1nashi/wintrash/internal/shellop"
)

var version = "0.1.1"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	cmd := strings.ToLower(args[0])
	rest := args[1:]

	switch cmd {
	case "put", "rm", "trash":
		return cmdPut(rest, stdout, stderr)
	case "list", "ls":
		return cmdList(rest, stdout, stderr)
	case "info":
		return cmdInfo(rest, stdout, stderr)
	case "restore":
		return cmdRestore(rest, stdout, stderr)
	case "empty":
		return cmdEmpty(rest, stdout, stderr)
	case "init":
		return cmdInit(rest, stdout, stderr)
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "wintrash %s\n", version)
		return 0
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "wintrash: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `wintrash - native Windows Recycle Bin CLI

Usage:
  wintrash <command> [flags] [args]

Commands:
  put <paths...>       Move files/directories to the Recycle Bin (aliases: rm, trash)
  list                 List items in the Recycle Bin (alias: ls)
  info                 Show Recycle Bin summary per drive
  restore <id|pattern> Restore item(s) (dry-run by default; pass --yes to execute)
  empty                Clean items from the Recycle Bin (dry-run by default; pass --yes to execute)
  init powershell|pwsh Print PowerShell helper function
  version              Print version

Common flags:
  --drive <C:>         Restrict to a specific drive
  --root <dir>         Override Recycle Bin directory (for isolated testing)
  --json               Output structured JSON
`)
}

// reorderFlags moves flag tokens before positional arguments so Go's flag package
// accepts flags appearing before or after positional arguments.
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flags []string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if strings.Contains(name, "=") {
				continue
			}
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func cmdPut(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("put", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "Preview items without moving to Recycle Bin")
	force := fs.Bool("force", false, "Ignore nonexistent paths")
	jsonOut := fs.Bool("json", false, "Output JSON")

	reordered := reorderFlags(args, map[string]bool{
		"dry-run": true,
		"force":   true,
		"json":    true,
	})
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	paths := fs.Args()
	if len(paths) == 0 {
		fmt.Fprintln(stderr, "wintrash put: please specify at least one path")
		return 2
	}

	var existing []string
	var skipped []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			if os.IsNotExist(err) && *force {
				skipped = append(skipped, p)
				continue
			}
			fmt.Fprintf(stderr, "wintrash put: %s: %v\n", p, err)
			return 1
		}
		existing = append(existing, p)
	}

	type putReport struct {
		DryRun  bool     `json:"dry_run"`
		Trashed []string `json:"trashed"`
		Skipped []string `json:"skipped,omitempty"`
	}

	if *dryRun || len(existing) == 0 {
		if *jsonOut {
			return writeJSON(stdout, stderr, putReport{DryRun: *dryRun, Trashed: existing, Skipped: skipped})
		}
		if len(existing) == 0 {
			fmt.Fprintln(stdout, "No existing paths to move to the Recycle Bin.")
			return 0
		}
		for _, p := range existing {
			fmt.Fprintf(stdout, "[dry-run] would move to Recycle Bin: %s\n", p)
		}
		return 0
	}

	if err := shellop.SendToTrash(existing); err != nil {
		fmt.Fprintf(stderr, "wintrash put: %v\n", err)
		return 1
	}

	if *jsonOut {
		return writeJSON(stdout, stderr, putReport{DryRun: false, Trashed: existing, Skipped: skipped})
	}
	for _, p := range existing {
		fmt.Fprintf(stdout, "Moved to Recycle Bin: %s\n", p)
	}
	return 0
}

func cmdList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	drive := fs.String("drive", "", "Filter by drive (e.g. C:)")
	filter := fs.String("filter", "", "Case-insensitive substring filter")
	sortBy := fs.String("sort", "date", "Sort order: date, size, path")
	limit := fs.Int("limit", 0, "Maximum number of items to display")
	root := fs.String("root", "", "Override Recycle Bin directory")
	jsonOut := fs.Bool("json", false, "Output JSON")

	reordered := reorderFlags(args, map[string]bool{
		"json": true,
	})
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	switch strings.ToLower(*sortBy) {
	case "date", "size", "path":
	default:
		fmt.Fprintf(stderr, "wintrash list: invalid --sort value %q (use date, size, or path)\n", *sortBy)
		return 2
	}

	items, err := recbin.Scan(recbin.ScanOptions{
		Root:   *root,
		Drive:  *drive,
		Filter: *filter,
		SortBy: *sortBy,
		Limit:  *limit,
	})
	if err != nil {
		fmt.Fprintf(stderr, "wintrash list: %v\n", err)
		return 1
	}

	if *jsonOut {
		if items == nil {
			items = []recbin.Item{}
		}
		return writeJSON(stdout, stderr, items)
	}

	if len(items) == 0 {
		fmt.Fprintln(stdout, "Recycle Bin is empty.")
		return 0
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDRIVE\tTYPE\tSIZE\tDELETED AT\tORIGINAL PATH")
	for _, it := range items {
		kind := "file"
		if it.IsDir {
			kind = "dir"
		}
		if !it.PayloadExists {
			kind = "orphan"
		}
		ts := "-"
		if !it.DeletedAt.IsZero() {
			ts = it.DeletedAt.Local().Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", it.ID, it.Drive, kind, formatBytes(it.Size), ts, it.OriginalPath)
	}
	_ = tw.Flush()
	return 0
}

type driveSummary struct {
	Drive  string    `json:"drive"`
	Count  int       `json:"count"`
	Size   int64     `json:"size"`
	Oldest time.Time `json:"oldest,omitempty"`
	Newest time.Time `json:"newest,omitempty"`
}

type infoReport struct {
	TotalCount int            `json:"total_count"`
	TotalSize  int64          `json:"total_size"`
	Oldest     time.Time      `json:"oldest,omitempty"`
	Newest     time.Time      `json:"newest,omitempty"`
	Drives     []driveSummary `json:"drives"`
}

func cmdInfo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("info", flag.ContinueOnError)
	fs.SetOutput(stderr)
	drive := fs.String("drive", "", "Filter by drive (e.g. C:)")
	root := fs.String("root", "", "Override Recycle Bin directory")
	jsonOut := fs.Bool("json", false, "Output JSON")

	reordered := reorderFlags(args, map[string]bool{
		"json": true,
	})
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	items, err := recbin.Scan(recbin.ScanOptions{
		Root:  *root,
		Drive: *drive,
	})
	if err != nil {
		fmt.Fprintf(stderr, "wintrash info: %v\n", err)
		return 1
	}

	report := buildInfoReport(items)
	if *jsonOut {
		return writeJSON(stdout, stderr, report)
	}

	if report.TotalCount == 0 {
		fmt.Fprintln(stdout, "Recycle Bin is empty.")
		return 0
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DRIVE\tITEMS\tSIZE\tOLDEST\tNEWEST")
	for _, d := range report.Drives {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\n", d.Drive, d.Count, formatBytes(d.Size), formatTime(d.Oldest), formatTime(d.Newest))
	}
	_ = tw.Flush()
	fmt.Fprintf(stdout, "\nTotal: %d item(s), %s (oldest: %s, newest: %s)\n",
		report.TotalCount, formatBytes(report.TotalSize), formatTime(report.Oldest), formatTime(report.Newest))
	return 0
}

func buildInfoReport(items []recbin.Item) infoReport {
	byDrive := make(map[string]*driveSummary)
	var report infoReport
	for _, it := range items {
		report.TotalCount++
		report.TotalSize += it.Size
		if !it.DeletedAt.IsZero() {
			if report.Oldest.IsZero() || it.DeletedAt.Before(report.Oldest) {
				report.Oldest = it.DeletedAt
			}
			if report.Newest.IsZero() || it.DeletedAt.After(report.Newest) {
				report.Newest = it.DeletedAt
			}
		}

		dKey := it.Drive
		if dKey == "" {
			dKey = "?"
		}
		ds, ok := byDrive[dKey]
		if !ok {
			ds = &driveSummary{Drive: dKey}
			byDrive[dKey] = ds
		}
		ds.Count++
		ds.Size += it.Size
		if !it.DeletedAt.IsZero() {
			if ds.Oldest.IsZero() || it.DeletedAt.Before(ds.Oldest) {
				ds.Oldest = it.DeletedAt
			}
			if ds.Newest.IsZero() || it.DeletedAt.After(ds.Newest) {
				ds.Newest = it.DeletedAt
			}
		}
	}

	keys := make([]string, 0, len(byDrive))
	for k := range byDrive {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	report.Drives = make([]driveSummary, 0, len(keys))
	for _, k := range keys {
		report.Drives = append(report.Drives, *byDrive[k])
	}
	return report
}

func cmdRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	toDir := fs.String("to", "", "Restore into a custom destination directory")
	overwrite := fs.Bool("overwrite", false, "Overwrite destination if it already exists")
	dryRun := fs.Bool("dry-run", false, "Preview restore without making changes (default)")
	yes := fs.Bool("yes", false, "Execute restore (required to move files)")
	root := fs.String("root", "", "Override Recycle Bin directory")
	jsonOut := fs.Bool("json", false, "Output JSON")

	reordered := reorderFlags(args, map[string]bool{
		"overwrite": true,
		"dry-run":   true,
		"yes":       true,
		"json":      true,
	})
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "wintrash restore: please specify an ID or pattern")
		return 2
	}
	query := fs.Arg(0)

	items, err := recbin.Scan(recbin.ScanOptions{Root: *root})
	if err != nil {
		fmt.Fprintf(stderr, "wintrash restore: %v\n", err)
		return 1
	}

	matched := matchItems(items, query)
	if len(matched) == 0 {
		fmt.Fprintf(stderr, "wintrash restore: no item matching %q\n", query)
		return 1
	}

	isDryRun := *dryRun || !*yes

	type restoreEntry struct {
		ID     string `json:"id"`
		From   string `json:"from"`
		To     string `json:"to"`
		Status string `json:"status"`
		Error  string `json:"error,omitempty"`
	}
	type restoreReport struct {
		DryRun  bool           `json:"dry_run"`
		Error   string         `json:"error,omitempty"`
		Results []restoreEntry `json:"results"`
	}

	plan, planErr := shellop.PlanRestoreBatch(matched, *toDir, *overwrite)
	if planErr != nil {
		report := restoreReport{
			DryRun:  isDryRun,
			Error:   planErr.Error(),
			Results: []restoreEntry{},
		}
		if *jsonOut {
			if rc := writeJSON(stdout, stderr, report); rc != 0 {
				return rc
			}
			return 1
		}
		fmt.Fprintf(stderr, "wintrash restore: %v\n", planErr)
		return 1
	}

	report := restoreReport{DryRun: isDryRun}
	exitCode := 0

	for _, p := range plan {
		it := p.Item
		if isDryRun {
			report.Results = append(report.Results, restoreEntry{
				ID:     it.ID,
				From:   it.PayloadPath,
				To:     p.Target,
				Status: "would-restore",
			})
			continue
		}

		res, rErr := shellop.RestoreItem(it, *toDir, *overwrite)
		if rErr != nil {
			exitCode = 1
			report.Results = append(report.Results, restoreEntry{
				ID:     it.ID,
				From:   it.PayloadPath,
				To:     p.Target,
				Status: "error",
				Error:  rErr.Error(),
			})
			continue
		}
		report.Results = append(report.Results, restoreEntry{
			ID:     res.ID,
			From:   res.From,
			To:     res.To,
			Status: "restored",
		})
	}

	if *jsonOut {
		if rc := writeJSON(stdout, stderr, report); rc != 0 {
			return rc
		}
		return exitCode
	}

	for _, e := range report.Results {
		if e.Status == "would-restore" {
			fmt.Fprintf(stdout, "[dry-run] would restore %s -> %s\n", e.ID, e.To)
		} else if e.Status == "restored" {
			fmt.Fprintf(stdout, "Restored %s -> %s\n", e.ID, e.To)
		} else {
			fmt.Fprintf(stderr, "Failed to restore %s: %s\n", e.ID, e.Error)
		}
	}
	if isDryRun {
		fmt.Fprintln(stdout, "Dry-run mode. Pass --yes to execute restore.")
	}
	return exitCode
}

func matchItems(items []recbin.Item, query string) []recbin.Item {
	qLower := strings.ToLower(query)
	// Prefer exact ID match if present.
	for _, it := range items {
		if strings.ToLower(it.ID) == qLower {
			return []recbin.Item{it}
		}
	}
	var matched []recbin.Item
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.ID), qLower) ||
			strings.Contains(strings.ToLower(it.OriginalPath), qLower) {
			matched = append(matched, it)
		}
	}
	return matched
}

func cmdEmpty(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("empty", flag.ContinueOnError)
	fs.SetOutput(stderr)
	olderThan := fs.String("older-than", "", "Only remove items older than duration (e.g. 30d, 72h)")
	drive := fs.String("drive", "", "Filter by drive (e.g. C:)")
	dryRun := fs.Bool("dry-run", false, "Preview deletion without removing files (default)")
	yes := fs.Bool("yes", false, "Execute permanent deletion (required to delete)")
	root := fs.String("root", "", "Override Recycle Bin directory")
	jsonOut := fs.Bool("json", false, "Output JSON")

	reordered := reorderFlags(args, map[string]bool{
		"dry-run": true,
		"yes":     true,
		"json":    true,
	})
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	var cutoff time.Time
	if *olderThan != "" {
		dur, err := parseAgeDuration(*olderThan)
		if err != nil {
			fmt.Fprintf(stderr, "wintrash empty: invalid --older-than %q: %v\n", *olderThan, err)
			return 2
		}
		cutoff = time.Now().Add(-dur)
	}

	items, err := recbin.Scan(recbin.ScanOptions{
		Root:  *root,
		Drive: *drive,
	})
	if err != nil {
		fmt.Fprintf(stderr, "wintrash empty: %v\n", err)
		return 1
	}

	var targets []recbin.Item
	for _, it := range items {
		if !cutoff.IsZero() {
			if it.DeletedAt.IsZero() || !it.DeletedAt.Before(cutoff) {
				continue
			}
		}
		targets = append(targets, it)
	}

	isDryRun := *dryRun || !*yes

	type emptyEntry struct {
		ID           string `json:"id"`
		OriginalPath string `json:"original_path"`
		Size         int64  `json:"size"`
		Status       string `json:"status"`
		Error        string `json:"error,omitempty"`
	}
	type emptyReport struct {
		DryRun     bool         `json:"dry_run"`
		OlderThan  string       `json:"older_than,omitempty"`
		TotalCount int          `json:"total_count"`
		TotalSize  int64        `json:"total_size"`
		Results    []emptyEntry `json:"results"`
	}

	report := emptyReport{
		DryRun:    isDryRun,
		OlderThan: *olderThan,
		Results:   []emptyEntry{},
	}
	exitCode := 0

	for _, it := range targets {
		report.TotalCount++
		report.TotalSize += it.Size
		if isDryRun {
			report.Results = append(report.Results, emptyEntry{
				ID:           it.ID,
				OriginalPath: it.OriginalPath,
				Size:         it.Size,
				Status:       "would-delete",
			})
			continue
		}
		if err := shellop.PurgeItem(it); err != nil {
			exitCode = 1
			report.Results = append(report.Results, emptyEntry{
				ID:           it.ID,
				OriginalPath: it.OriginalPath,
				Size:         it.Size,
				Status:       "error",
				Error:        err.Error(),
			})
			continue
		}
		report.Results = append(report.Results, emptyEntry{
			ID:           it.ID,
			OriginalPath: it.OriginalPath,
			Size:         it.Size,
			Status:       "deleted",
		})
	}

	if *jsonOut {
		if rc := writeJSON(stdout, stderr, report); rc != 0 {
			return rc
		}
		return exitCode
	}

	if report.TotalCount == 0 {
		fmt.Fprintln(stdout, "No matching items to clean.")
		return 0
	}

	for _, e := range report.Results {
		if e.Status == "would-delete" {
			fmt.Fprintf(stdout, "[dry-run] would permanently delete %s (%s) %s\n", e.ID, formatBytes(e.Size), e.OriginalPath)
		} else if e.Status == "deleted" {
			fmt.Fprintf(stdout, "Permanently deleted %s (%s) %s\n", e.ID, formatBytes(e.Size), e.OriginalPath)
		} else {
			fmt.Fprintf(stderr, "Failed to delete %s: %s\n", e.ID, e.Error)
		}
	}
	fmt.Fprintf(stdout, "\nTotal: %d item(s), %s\n", report.TotalCount, formatBytes(report.TotalSize))
	if isDryRun {
		fmt.Fprintln(stdout, "Dry-run mode. Pass --yes to permanently delete.")
	}
	return exitCode
}

func parseAgeDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, errors.New("empty duration")
	}
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseFloat(daysStr, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid day count %q", daysStr)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, errors.New("duration must be non-negative")
	}
	return d, nil
}

func cmdInit(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "wintrash init: usage: wintrash init powershell|pwsh")
		return 2
	}
	switch strings.ToLower(args[0]) {
	case "powershell", "pwsh":
		fmt.Fprint(stdout, `# Add to your $PROFILE:
function Invoke-WinTrash {
    [CmdletBinding()]
    param(
        [Parameter(ValueFromRemainingArguments = $true)]
        [string[]]$Args
    )
    & wintrash put @Args
}

Set-Alias -Name trash -Value Invoke-WinTrash
`)
		return 0
	default:
		fmt.Fprintf(stderr, "wintrash init: unsupported shell %q (supported: powershell, pwsh)\n", args[0])
		return 2
	}
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "wintrash: encode JSON: %v\n", err)
		return 1
	}
	return 0
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}
