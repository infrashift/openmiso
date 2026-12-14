// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package debug implements the `miso debug` command. The command records
// data from an agent for a period of time. It writes the data to a directory
// or to a compressed archive.
package debug

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/hashicorp/cli"
	"github.com/hashicorp/go-multierror"
	"golang.org/x/sync/errgroup"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

const (
	// debugInterval is the default interval between two captures of the
	// dynamic data.
	debugInterval = 30 * time.Second

	// debugDuration is the default total time of the command.
	debugDuration = 5 * time.Minute

	// debugDurationGrace is the time that the command adds to the duration.
	// Then the command can capture all intervals in the duration.
	debugDurationGrace = 2 * time.Second

	// debugMinInterval is the minimum interval. It prevents a denial of
	// service by accident.
	debugMinInterval = 5 * time.Second

	// debugMinDuration is the minimum duration. The command needs this time
	// to collect all data.
	debugMinDuration = 10 * time.Second

	// debugArchiveExtension is the extension of the archive file.
	debugArchiveExtension = ".tar.gz"

	// debugProtocolVersion is the version of the format of the package. When
	// the format changes, increase this version. Then a client can find the
	// packages that it supports.
	debugProtocolVersion = 1

	// debugDirMode is the mode of each directory that the command makes. The
	// data can contain the configuration and the logs of the agent, so only
	// the owner can read it.
	debugDirMode os.FileMode = 0o700

	// debugFileMode is the mode of each file that the command writes.
	debugFileMode os.FileMode = 0o600
)

// New returns the `debug` command. The command writes its output to ui.
func New(ui cli.Ui) *cmd {
	ui = &cli.PrefixedUi{
		OutputPrefix: "==> ",
		InfoPrefix:   "    ",
		ErrorPrefix:  "==> ",
		Ui:           ui,
	}

	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	// flags
	interval time.Duration
	duration time.Duration
	output   string
	archive  bool
	capture  []string
	client   *api.Client
	// validateTiming tells if prepare checks the interval and the duration.
	// Tests set it to false.
	validateTiming bool
	// timeNow gives the time for the names of the interval directories.
	// Tests replace it.
	timeNow func() time.Time // semscope: allow(NASA-P10-09) tests replace the clock.
}

// debugIndex is the summary of the data that the command records. The
// command writes it as JSON to the root of the output. Each field
// agrees with one or more files.
type debugIndex struct {
	// Version is the version of the debug package.
	Version int
	// AgentVersion is the version of the target agent.
	AgentVersion string

	Interval string
	Duration string

	Targets []string
}

// timeDateFormat is time.RFC3339 with hyphens in place of colons. The tar
// command thinks that a colon in a file name shows a remote host. The hyphens
// let a user extract the files without the --force-local flag.
const timeDateFormat = "2006-01-02T15-04-05Z0700"

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	defaultFilename := fmt.Sprintf("consul-debug-%v", time.Now().Format(timeDateFormat))

	c.flags.Var((*flags.AppendSliceValue)(&c.capture), "capture",
		fmt.Sprintf("One or more types of information to capture. This can be used "+
			"to capture a subset of information, and defaults to capturing "+
			"everything available. Possible information for capture: %s. "+
			"This can be repeated multiple times.", strings.Join(defaultTargets(), ", ")))
	c.flags.DurationVar(&c.interval, "interval", debugInterval,
		fmt.Sprintf("The interval in which to capture dynamic information such as "+
			"telemetry, and profiling. Defaults to %s.", debugInterval))
	c.flags.DurationVar(&c.duration, "duration", debugDuration,
		fmt.Sprintf("The total time to record information. "+
			"Defaults to %s.", debugDuration))
	c.flags.BoolVar(&c.archive, "archive", true, "Boolean value for if the files "+
		"should be archived and compressed. Setting this to false will skip the "+
		"archive step and leave the directory of information on the current path.")
	c.flags.StringVar(&c.output, "output", defaultFilename, "The path "+
		"to the compressed archive that will be created with the "+
		"information after collection.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)

	c.validateTiming = true
	c.timeNow = func() time.Time {
		return time.Now().UTC()
	}
}

// Run runs the command with the arguments args. It returns the exit code.
func (c *cmd) Run(args []string) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	version, ok := c.setup(args)
	if !ok {
		return 1
	}

	archiveName := c.output
	// Show the final file path of the archive to the user.
	if c.archive {
		archiveName += debugArchiveExtension
	}
	c.showSummary(version, archiveName)

	// Add the grace period. Then the command captures all intervals in the
	// duration.
	c.duration += debugDurationGrace

	// Capture the static data of the target agent.
	if err := c.captureStatic(); err != nil {
		c.UI.Warn(fmt.Sprintf("Static capture failed: %v", err))
	}

	// Capture the dynamic data of the target agent. This blocks for the
	// duration.
	if err := c.captureDynamic(ctx); err != nil {
		c.UI.Error(fmt.Sprintf("Error encountered during collection: %v", err))
	}

	if !c.finish(version) {
		return 1
	}

	c.UI.Info(fmt.Sprintf("Saved debug archive: %s", archiveName))
	return 0
}

// setup parses the arguments args, connects to the agent and prepares the
// capture. It returns the version of the agent. On an error, it shows the
// error and returns false.
func (c *cmd) setup(args []string) (string, bool) {
	if err := c.flags.Parse(args); err != nil {
		c.UI.Error(fmt.Sprintf("Error parsing flags: %s", err))
		return "", false
	}

	if len(c.flags.Args()) > 0 {
		c.UI.Error("debug: Too many arguments provided, expected 0")
		return "", false
	}

	// Connect to the agent.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return "", false
	}
	c.client = client

	version, err := c.prepare()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Capture validation failed: %v", err))
		return "", false
	}
	return version, true
}

// showSummary shows the settings of the capture to the user.
func (c *cmd) showSummary(version, archiveName string) {
	c.UI.Output("Starting debugger and capturing static information...")
	c.UI.Info(fmt.Sprintf(" Agent Version: '%s'", version))

	// Show the metadata of the target agent.
	c.UI.Info(fmt.Sprintf("      Interval: '%s'", c.interval))
	c.UI.Info(fmt.Sprintf("      Duration: '%s'", c.duration))
	c.UI.Info(fmt.Sprintf("        Output: '%s'", archiveName))
	c.UI.Info(fmt.Sprintf("       Capture: '%s'", strings.Join(c.capture, ", ")))
}

// captureDynamic captures the dynamic data of the target agent. It blocks
// for the duration. When the user selects no dynamic target, it returns
// immediately.
func (c *cmd) captureDynamic(ctx context.Context) error {
	if !c.captureTarget(targetMetrics) && !c.captureTarget(targetLogs) && !c.captureTarget(targetProfiles) {
		return nil
	}
	g := new(errgroup.Group)
	g.Go(func() error {
		return c.captureInterval(ctx)
	})
	g.Go(func() error {
		return c.captureLongRunning(ctx)
	})
	return g.Wait()
}

// finish writes the index document to the output directory. When the archive
// flag is true, it also makes the archive. On an error, it shows the error
// and returns false.
func (c *cmd) finish(version string) bool {
	// Record the data for the index at the root of the archive.
	index := &debugIndex{
		Version:      debugProtocolVersion,
		AgentVersion: version,
		Interval:     c.interval.String(),
		Duration:     c.duration.String(),
		Targets:      c.capture,
	}
	if err := writeJSONFile(filepath.Join(c.output, "index.json"), index); err != nil {
		c.UI.Error(fmt.Sprintf("Error creating index document: %v", err))
		return false
	}

	if !c.archive {
		return true
	}
	if err := c.createArchive(); err != nil {
		c.UI.Warn(fmt.Sprintf("Archive creation failed: %v", err))
		return false
	}
	return true
}

// prepare checks the settings and the targets against the agent. Then it
// makes the output directory. It returns the version of the agent.
func (c *cmd) prepare() (string, error) {
	if err := c.checkTiming(); err != nil {
		return "", err
	}

	// Get the data of the agent that the checks need.
	self, err := c.client.Agent().Self()
	if err != nil {
		return "", fmt.Errorf("error querying target agent: %w. verify connectivity and agent address", err)
	}

	version, ok := self["Config"]["Version"].(string)
	if !ok {
		return "", errors.New("agent response did not contain version key")
	}

	if err := c.resolveTargets(self["DebugConfig"]); err != nil {
		return "", err
	}

	if err := c.makeOutputDir(); err != nil {
		return version, err
	}
	return version, nil
}

// checkTiming checks that the duration and the interval are not too short.
// When validateTiming is false, it does no check.
func (c *cmd) checkTiming() error {
	if !c.validateTiming {
		return nil
	}

	if c.duration < debugMinDuration {
		return fmt.Errorf("duration must be longer than %s", debugMinDuration)
	}

	if c.interval < debugMinInterval {
		return fmt.Errorf("interval must be longer than %s", debugMinInterval)
	}

	if c.duration < c.interval {
		return fmt.Errorf("duration (%s) must be longer than interval (%s)", c.duration, c.interval)
	}
	return nil
}

// resolveTargets sets the targets of the capture. When the user gives no
// target, the command captures all default targets. When the agent does not
// serve pprof, the command removes the pprof target. debugConfig is the
// DebugConfig part of the data of the agent.
func (c *cmd) resolveTargets(debugConfig map[string]interface{}) error {
	if len(c.capture) == 0 {
		c.capture = defaultTargets()
	}

	pprof, err := agentServesPprof(debugConfig)
	if err != nil {
		return err
	}
	if !pprof {
		var removed bool
		c.capture, removed = removeTarget(c.capture, targetProfiles)
		if removed {
			c.UI.Warn("[WARN] Unable to capture pprof. Set enable_debug to true on target agent to enable profiling.")
		}
	}

	for _, t := range c.capture {
		if !allowedTarget(t) {
			return fmt.Errorf("target not found: %s", t)
		}
	}
	return nil
}

// removeTarget returns a copy of targets without each instance of target. It
// also tells if it removed an instance.
func removeTarget(targets []string, target string) ([]string, bool) {
	kept := make([]string, 0, len(targets))
	for _, t := range targets {
		if t != target {
			kept = append(kept, t)
		}
	}
	return kept, len(kept) < len(targets)
}

// makeOutputDir makes the output directory and its parent directories. Each
// directory gets the mode debugDirMode. The output directory must not exist
// before. makeOutputDir also cleans the output path. A path with a slash at
// the end then gives the archive a correct name next to the directory.
func (c *cmd) makeOutputDir() error {
	// filepath.Clean changes an empty path to ".". Keep the empty path, so
	// that the command shows that the path is not correct.
	if c.output != "" {
		c.output = filepath.Clean(c.output)
	}

	if err := os.MkdirAll(filepath.Dir(c.output), debugDirMode); err != nil {
		return fmt.Errorf("could not create output directory: %w", err)
	}

	// os.Mkdir fails when the path exists, so no race can occur between
	// a check and the call that makes the directory.
	err := os.Mkdir(c.output, debugDirMode)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("output directory already exists: %s", c.output)
	}
	if err != nil {
		return fmt.Errorf("could not create output directory: %w", err)
	}
	return nil
}

// captureStatic captures the static data of the target agent. It writes the
// data to the output path.
func (c *cmd) captureStatic() error {
	var errs error

	if c.captureTarget(targetHost) {
		host, err := c.client.Agent().Host()
		if err != nil {
			errs = multierror.Append(errs, err)
		}
		if err := writeJSONFile(filepath.Join(c.output, targetHost+".json"), host); err != nil {
			errs = multierror.Append(errs, err)
		}
	}

	if c.captureTarget(targetAgent) {
		agent, err := c.client.Agent().Self()
		if err != nil {
			errs = multierror.Append(errs, err)
		}
		if err := writeJSONFile(filepath.Join(c.output, targetAgent+".json"), agent); err != nil {
			errs = multierror.Append(errs, err)
		}
	}

	if c.captureTarget(targetMembers) {
		members, err := c.client.Agent().Members(true)
		if err != nil {
			errs = multierror.Append(errs, err)
		}
		if err := writeJSONFile(filepath.Join(c.output, targetMembers+".json"), members); err != nil {
			errs = multierror.Append(errs, err)
		}
	}
	return errs
}

// writeJSONFile writes content as indented JSON to a new file with the name
// filename. The file gets the mode debugFileMode.
func writeJSONFile(filename string, content interface{}) error {
	marshaled, err := json.MarshalIndent(content, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(filename, marshaled, debugFileMode)
}

// createFile opens the file at path for a write. When the file does not
// exist, createFile makes it with the mode debugFileMode. When the file
// exists, createFile removes its data.
func createFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, debugFileMode) //nolint:gosec // G304: the command makes the path in its own output directory.
}

// closeBody closes the response body r after a read.
func closeBody(r io.Closer) {
	_ = r.Close() //nolint:errcheck // the command has read the data that it needs. semscope: allow(NASA-P10-07) the command has read the data that it needs.
}

// writeStream copies the data of r to the file at path. It closes r.
func writeStream(r io.ReadCloser, path string) (err error) {
	defer closeBody(r)

	fh, err := createFile(path)
	if err != nil {
		return err
	}
	defer func() { err = firstError(err, fh.Close()) }()

	_, err = bufio.NewReader(r).WriteTo(fh)
	return err
}

// captureInterval captures the dynamic targets at each interval. It blocks
// for the duration of the command. The duration flag sets the duration.
func (c *cmd) captureInterval(ctx context.Context) error {
	intervalChn := time.NewTicker(c.interval)
	defer intervalChn.Stop()
	durationChn := time.After(c.duration)
	intervalCount := 0

	c.UI.Output(fmt.Sprintf("Beginning capture interval %s (%d)", time.Now().UTC(), intervalCount))

	err := c.captureShortLived() //nolint:contextcheck // the api calls Debug.Heap and Debug.Goroutine take no context.
	if err != nil {
		return err
	}
	c.UI.Output(fmt.Sprintf("Capture successful %s (%d)", time.Now().UTC(), intervalCount))
	// semscope: allow(NASA-P10-02) the loop ends when the duration ends or when ctx ends.
	for {
		select {
		case t := <-intervalChn.C:
			intervalCount++
			err := c.captureShortLived() //nolint:contextcheck // the api calls Debug.Heap and Debug.Goroutine take no context.
			if err != nil {
				return err
			}
			c.UI.Output(fmt.Sprintf("Capture successful %s (%d)", t.UTC(), intervalCount))
		case <-durationChn:
			intervalChn.Stop()
			return nil
		case <-ctx.Done():
			return errors.New("stopping collection due to shutdown signal")
		}
	}
}

// captureShortLived captures the heap and goroutine profiles of the agent
// into a new interval directory.
func (c *cmd) captureShortLived() error {
	if !c.captureTarget(targetProfiles) {
		return nil
	}

	dir, err := makeIntervalDir(c.output, c.timeNow())
	if err != nil {
		return err
	}

	g := new(errgroup.Group)
	g.Go(func() error {
		return c.captureHeap(dir)
	})
	g.Go(func() error {
		return c.captureGoRoutines(dir)
	})
	return g.Wait()
}

// makeIntervalDir makes the directory for the time now in base. The
// directory gets the mode debugDirMode.
func makeIntervalDir(base string, now time.Time) (string, error) {
	dir := filepath.Join(base, now.Format(timeDateFormat))
	if err := os.MkdirAll(dir, debugDirMode); err != nil {
		return "", fmt.Errorf("failed to create output directory %v: %w", dir, err)
	}
	return dir, nil
}

// captureLongRunning captures the targets that stream data for the full
// duration: the CPU profile, the trace, the logs and the metrics.
func (c *cmd) captureLongRunning(ctx context.Context) error {
	g := new(errgroup.Group)

	if c.captureTarget(targetProfiles) {
		g.Go(func() error {
			// Use ctx without a timeout. Then the agent can send all of the profile.
			return c.captureProfile(ctx)
		})

		g.Go(func() error {
			// Use ctx without a timeout. Then the agent can send all of the trace.
			return c.captureTrace(ctx)
		})
	}
	if c.captureTarget(targetLogs) {
		g.Go(func() error {
			logCtx, cancel := context.WithTimeout(ctx, c.duration)
			defer cancel()
			return c.captureLogs(logCtx)
		})
	}
	if c.captureTarget(targetMetrics) {
		g.Go(func() error {
			metricsCtx, cancel := context.WithTimeout(ctx, c.duration)
			defer cancel()
			return c.captureMetrics(metricsCtx)
		})
	}

	return g.Wait()
}

// captureGoRoutines writes the goroutine profile of the agent to outputDir.
func (c *cmd) captureGoRoutines(outputDir string) error {
	gr, err := c.client.Debug().Goroutine()
	if err != nil {
		return fmt.Errorf("failed to collect goroutine profile: %w", err)
	}

	return os.WriteFile(filepath.Join(outputDir, "goroutine.prof"), gr, debugFileMode)
}

// captureTrace writes a trace of the agent for one interval to the output
// directory.
func (c *cmd) captureTrace(ctx context.Context) error {
	prof, err := c.client.Debug().PProf(ctx, "trace", int(c.interval.Seconds()))
	if err != nil {
		return fmt.Errorf("failed to collect trace: %w", err)
	}
	return writeStream(prof, filepath.Join(c.output, "trace.out"))
}

// captureProfile writes a CPU profile of the agent for the full duration to
// the output directory.
func (c *cmd) captureProfile(ctx context.Context) error {
	prof, err := c.client.Debug().PProf(ctx, "profile", int(c.duration.Seconds()))
	if err != nil {
		return fmt.Errorf("failed to collect cpu profile: %w", err)
	}
	return writeStream(prof, filepath.Join(c.output, "profile.prof"))
}

// captureHeap writes the heap profile of the agent to outputDir.
func (c *cmd) captureHeap(outputDir string) error {
	heap, err := c.client.Debug().Heap()
	if err != nil {
		return fmt.Errorf("failed to collect heap profile: %w", err)
	}

	return os.WriteFile(filepath.Join(outputDir, "heap.prof"), heap, debugFileMode)
}

// captureLogs writes the log lines of the agent to the output directory
// until ctx ends.
func (c *cmd) captureLogs(ctx context.Context) (err error) {
	q := (&api.QueryOptions{}).WithContext(ctx)
	logCh, err := c.client.Agent().Monitor("TRACE", ctx.Done(), q) //nolint:contextcheck // Monitor gets ctx through the query options q.
	if err != nil {
		return err
	}

	// Make the log file.
	f, err := createFile(filepath.Join(c.output, "miso.log"))
	if err != nil {
		return err
	}
	defer func() { err = firstError(err, f.Close()) }()

	// semscope: allow(NASA-P10-02) the loop ends when the log stream ends or when ctx ends.
	for {
		select {
		case line := <-logCh:
			if line == "" {
				return nil
			}
			if _, err = f.WriteString(line + "\n"); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// captureMetrics writes the metrics stream of the agent to the output
// directory until ctx ends.
func (c *cmd) captureMetrics(ctx context.Context) (err error) {
	stream, err := c.client.Agent().MetricsStream(ctx)
	if err != nil {
		return err
	}
	defer closeBody(stream)

	fh, err := createFile(filepath.Join(c.output, "metrics.json"))
	if err != nil {
		return fmt.Errorf("failed to create metrics file: %w", err)
	}
	defer func() { err = firstError(err, fh.Close()) }()

	_, err = bufio.NewReader(stream).WriteTo(fh)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("failed to copy metrics to file: %w", err)
	}
	return nil
}

// allowedTarget returns true if target is a known name of a capture target.
func allowedTarget(target string) bool {
	return slices.Contains(defaultTargets(), target) || slices.Contains(deprecatedTargets(), target)
}

// captureTarget returns true if the user selects the capture target.
func (c *cmd) captureTarget(target string) bool {
	for _, dt := range c.capture {
		if dt == target {
			return true
		}
		if target == targetMembers && dt == targetCluster {
			return true
		}
	}
	return false
}

// createArchive writes the files of the output directory to a gzip tar
// archive. Then it removes the output directory.
func (c *cmd) createArchive() error {
	path := c.output + debugArchiveExtension

	tempName, err := c.createArchiveTemp(path)
	if err != nil {
		return err
	}

	if err := os.Rename(tempName, path); err != nil {
		return err
	}
	// Sync the directory. Then the rename stays after a crash.
	if err := syncParentDir(path); err != nil {
		return err
	}

	// Remove the directory that is now in the archive.
	if err := os.RemoveAll(c.output); err != nil {
		return fmt.Errorf("failed to remove archived directory: %w", err)
	}

	return nil
}

// syncParentDir syncs the directory that contains the file name.
func syncParentDir(name string) (err error) {
	f, err := os.Open(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer func() { err = firstError(err, f.Close()) }()

	return f.Sync()
}

// createArchiveTemp writes the archive to a new temporary file in the
// directory of path. It returns the name of the temporary file. On an error,
// it removes the temporary file.
func (c *cmd) createArchiveTemp(path string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp")
	if err != nil {
		return "", fmt.Errorf("failed to create compressed temp archive: %w", err)
	}

	tempName := f.Name()
	if err := c.writeArchive(f); err != nil {
		return "", errors.Join(err, os.Remove(tempName))
	}
	return tempName, nil
}

// writeArchive writes a gzip tar archive of the output directory to f. It
// syncs and closes f.
func (c *cmd) writeArchive(f *os.File) error {
	g := gzip.NewWriter(f)
	t := tar.NewWriter(g)

	err := filepath.Walk(c.output, func(file string, fi os.FileInfo, walkErr error) error {
		return c.addToArchive(t, file, fi, walkErr)
	})
	if err != nil {
		err = fmt.Errorf("failed to walk output path for archive: %w", err)
	}

	// Close the writers in the correct order (tar, then gzip). Then the
	// command knows if they worked. Keep the first error.
	err = firstError(err, t.Close())
	err = firstError(err, g.Close())

	// Flush the data of the temporary file to the disk.
	if err == nil {
		err = f.Sync()
	}
	return firstError(err, f.Close())
}

// addToArchive writes the header of file to t. When file is a regular file,
// it also writes the data of file. walkErr is the error that filepath.Walk
// gives for file.
func (c *cmd) addToArchive(t *tar.Writer, file string, fi os.FileInfo, walkErr error) error {
	if walkErr != nil {
		return fmt.Errorf("failed to walk filepath for archive: %w", walkErr)
	}

	header, err := tar.FileInfoHeader(fi, fi.Name())
	if err != nil {
		return fmt.Errorf("failed to create compressed archive header: %w", err)
	}

	header.Name = filepath.Join(filepath.Base(c.output), strings.TrimPrefix(file, c.output))

	if err = t.WriteHeader(header); err != nil {
		return fmt.Errorf("failed to write compressed archive header: %w", err)
	}

	// Copy only regular files.
	if !fi.Mode().IsRegular() {
		return nil
	}
	return copyFileTo(t, file)
}

// copyFileTo copies the data of the file at path to w.
func copyFileTo(w io.Writer, path string) (err error) {
	f, err := os.Open(path) //nolint:gosec // G304: the command walks its own output directory.
	if err != nil {
		return fmt.Errorf("failed to open target files for archive: %w", err)
	}
	defer func() { err = firstError(err, f.Close()) }()

	if _, err = io.Copy(w, f); err != nil {
		return fmt.Errorf("failed to copy files for archive: %w", err)
	}
	return nil
}

// firstError returns err when err is not nil. Else it returns next.
func firstError(err, next error) error {
	if err != nil {
		return err
	}
	return next
}

const (
	targetMetrics  = "metrics"
	targetLogs     = "logs"
	targetProfiles = "pprof"
	targetHost     = "host"
	targetAgent    = "agent"
	targetMembers  = "members"
	// targetCluster is the old name of targetMembers. Use targetMembers.
	targetCluster = "cluster"
)

// defaultTargets returns the targets that the command captures by default.
func defaultTargets() []string {
	return []string{
		targetMetrics,
		targetLogs,
		targetProfiles,
		targetHost,
		targetAgent,
		targetMembers,
	}
}

// deprecatedTargets returns the old target names that the command still
// accepts.
func deprecatedTargets() []string {
	return []string{targetCluster}
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return "Records a debugging archive for operators"
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const help = `
Usage: miso debug [options]

  Monitors an OpenMiso agent for the specified period of time, recording
  information about the agent, cluster, and environment to an archive
  written to the specified path.

  If ACLs are enabled, an 'operator:read' token must be supplied in order
  to perform this operation.

  To create a debug archive in the current directory for the default
  duration and interval, capturing all information available:

      $ miso debug

  The command stores captured data at the configured output path
  through the duration, and will archive the data at the same
  path if interrupted.

  Flags can be used to customize the duration and interval of the
  operation. Duration is the total time to capture data for from the target
  agent and interval controls how often dynamic data such as metrics
  are scraped.

      $ miso debug -interval=20s -duration=1m

  The capture flag can be specified multiple times to limit information
  retrieved.

      $ miso debug -capture metrics -capture agent

  By default, the archive containing the debugging information is
  saved to the current directory as a .tar.gz file. The
  output path can be specified, as well as an option to disable
  archiving, leaving the directory intact.

      $ miso debug -output=/foo/bar/my-debugging -archive=false

  Note: Information collected by this command has the potential
  to be highly sensitive. Sensitive material such as ACL tokens and
  other commonly secret material are redacted automatically, but we
  strongly recommend review of the data within the archive prior to
  transmitting it.

  For a full list of options and examples, please see the OpenMiso
  documentation.
`

// agentServesPprof tells if the agent serves the pprof endpoints. The agent
// serves them when enable_debug is true. With ACLs, it also serves them to a
// token with operator:read.
func agentServesPprof(debugConfig map[string]interface{}) (bool, error) {
	enableDebug, ok := debugConfig["EnableDebug"].(bool)
	if !ok {
		return false, fmt.Errorf("agent response did not contain EnableDebug key")
	}
	aclsEnabled, ok := debugConfig["ACLsEnabled"].(bool)
	if !ok {
		return false, fmt.Errorf("agent response did not contain ACLsEnabled key")
	}
	return enableDebug || aclsEnabled, nil
}
