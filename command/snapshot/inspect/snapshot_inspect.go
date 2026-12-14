// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package inspect

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/hashicorp/go-msgpack/v2/codec"
	"github.com/hashicorp/raft"
	"github.com/infrashift/openmiso/agent/consul/fsm"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/snapshot"
)

// New returns the "miso snapshot inspect" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso snapshot inspect" command.
type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	help   string
	format string

	// flags
	kvDetails bool
	kvDepth   int
	kvFilter  string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.kvDetails, "kvdetails", false,
		"Provides a detailed KV space usage breakdown for any KV data that's been stored.")
	c.flags.IntVar(&c.kvDepth, "kvdepth", 2,
		"Can only be used with -kvdetails. The key prefix depth used to breakdown KV store data. Defaults to 2.")
	c.flags.StringVar(&c.kvFilter, "kvfilter", "",
		"Can only be used with -kvdetails. Limits KV key breakdown using this prefix filter.")
	c.flags.StringVar(
		&c.format,
		"format",
		PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(GetSupportedFormats(), "|")))

	c.help = flags.Usage(help, c.flags)
}

// MetadataInfo holds the metadata of the snapshot for the formatter.
type MetadataInfo struct {
	ID      string
	Size    int64
	Index   uint64
	Term    uint64
	Version raft.SnapshotVersion
}

// SnapshotInfo holds the stats of the snapshot while the command reads it.
type SnapshotInfo struct {
	Meta        MetadataInfo
	Stats       map[structs.MessageType]typeStats
	StatsKV     map[string]typeStats
	TotalSize   int
	TotalSizeKV int
}

// OutputFormat holds the sorted stats of the snapshot for the formatter.
type OutputFormat struct {
	Meta        *MetadataInfo
	Stats       []typeStats
	StatsKV     []typeStats
	TotalSize   int
	TotalSizeKV int
}

// Run reads the snapshot file and shows a summary of the data in it.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	file, ok := c.fileArg()
	if !ok {
		return 1
	}
	if c.kvDetails && c.kvDepth < 0 {
		c.UI.Error(fmt.Sprintf("Invalid -kvdepth value %d: the value must be 0 or more", c.kvDepth))
		return 1
	}

	// Open the file.
	f, err := os.Open(file) //nolint:gosec // G304: the operator gives the path of the snapshot file.
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error opening snapshot file: %s", err))
		return 1
	}
	defer func() {
		_ = f.Close() //nolint:errcheck // the command only reads the file. semscope: allow(NASA-P10-07) the command only reads the file.
	}()

	readFile, tempFile, meta, ok := c.openSnapshot(file, f)
	if !ok {
		return 1
	}
	if tempFile != nil {
		defer c.removeTempFile(tempFile)
	}

	info, err := c.enhance(readFile)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error extracting snapshot data: %s", err))
		return 1
	}

	return c.output(meta, &info)
}

// fileArg returns the FILE argument. It shows an error and returns false
// when the number of arguments is not 1.
func (c *cmd) fileArg() (string, bool) {
	args := c.flags.Args()
	switch len(args) {
	case 0:
		c.UI.Error("Missing FILE argument")
		return "", false
	case 1:
		return args[0], true
	default:
		c.UI.Error(fmt.Sprintf("Too many arguments (expected 1, got %d)", len(args)))
		return "", false
	}
}

// openSnapshot returns the reader of the raft snapshot data and the
// metadata of the snapshot. For an archive, it also returns the temporary
// file that the caller must remove. The function shows an error and returns
// false when it cannot read the snapshot.
func (c *cmd) openSnapshot(file string, f *os.File) (io.Reader, *os.File, *raft.SnapshotMeta, bool) {
	if strings.ToLower(filepath.Base(file)) == "state.bin" {
		// This file is an internal raw raft snapshot. It is not a gzipped
		// archive from the API. The command reads it directly.
		meta, ok := c.readRawMeta(file)
		return f, nil, meta, ok
	}

	readFile, meta, err := snapshot.Read(logging.NewHclogStderr(), f)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading snapshot: %s", err))
		return nil, nil, nil, false
	}
	return readFile, readFile, meta, true
}

// removeTempFile closes and removes the temporary file of the snapshot data.
// The file has secrets in it, so the function shows an error when it cannot
// remove the file.
func (c *cmd) removeTempFile(tempFile *os.File) {
	if err := tempFile.Close(); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to close temp snapshot: %v", err))
	}
	if err := os.Remove(tempFile.Name()); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to clean up temp snapshot: %v", err))
	}
}

// readRawMeta reads the meta.json file in the directory of the raw state.bin
// file. It shows an error and returns false when the file is not there or
// is not good.
func (c *cmd) readRawMeta(file string) (*raft.SnapshotMeta, bool) {
	metaRaw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "meta.json"))
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading meta.json from internal snapshot dir: %s", err))
		return nil, false
	}
	var metaDecoded raft.SnapshotMeta
	if err := json.Unmarshal(metaRaw, &metaDecoded); err != nil {
		c.UI.Error(fmt.Sprintf("Error parsing meta.json from internal snapshot dir: %s", err))
		return nil, false
	}
	return &metaDecoded, true
}

// output formats the summary and shows it. It returns the exit code of the
// command.
func (c *cmd) output(meta *raft.SnapshotMeta, info *SnapshotInfo) int {
	formatter, err := NewFormatter(c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error outputting enhanced snapshot data: %s", err))
		return 1
	}

	in := &OutputFormat{
		Meta: &MetadataInfo{
			ID:      meta.ID,
			Size:    meta.Size,
			Index:   meta.Index,
			Term:    meta.Term,
			Version: meta.Version,
		},
		// Sort the stats to make them easy for a person to read.
		Stats:       generateStats(info),
		StatsKV:     generateKVStats(info),
		TotalSize:   info.TotalSize,
		TotalSizeKV: info.TotalSizeKV,
	}

	out, err := formatter.Format(in)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	c.UI.Output(out)
	return 0
}

type typeStats struct {
	Name  string
	Sum   int
	Count int
}

// generateStats formats the stats for the output struct
// that's used to produce the printed output the user sees.
func generateStats(info *SnapshotInfo) []typeStats {
	ss := make([]typeStats, 0, len(info.Stats))

	for _, s := range info.Stats {
		ss = append(ss, s)
	}

	ss = sortTypeStats(ss)

	return ss
}

// generateKVStats reformats the KV stats to work with
// the output struct that's used to produce the printed
// output the user sees.
func generateKVStats(info *SnapshotInfo) []typeStats {
	kvLen := len(info.StatsKV)
	if kvLen > 0 {
		ks := make([]typeStats, 0, kvLen)

		for _, s := range info.StatsKV {
			ks = append(ks, s)
		}

		ks = sortTypeStats(ks)

		return ks
	}

	return nil
}

// sortTypeStats sorts the stat slice by size and then
// alphabetically in the case the size is identical
func sortTypeStats(stats []typeStats) []typeStats {
	sort.Slice(stats, func(i, j int) bool {
		// sort alphabetically if size is equal
		if stats[i].Sum == stats[j].Sum {
			return stats[i].Name < stats[j].Name
		}

		return stats[i].Sum > stats[j].Sum
	})

	return stats
}

// countingReader counts the bytes that the command reads from the snapshot.
type countingReader struct {
	wrappedReader io.Reader
	read          int
}

// Read reads from the wrapped reader and adds the number of bytes to the
// count. A reader can return data and an error together, so the function
// always adds n.
func (r *countingReader) Read(p []byte) (n int, err error) {
	n, err = r.wrappedReader.Read(p)
	r.read += n
	return n, err
}

// `enhance` reads each item of the snapshot and puts its size in the stats.
func (c *cmd) enhance(file io.Reader) (SnapshotInfo, error) {
	info := SnapshotInfo{
		Stats:       make(map[structs.MessageType]typeStats),
		StatsKV:     make(map[string]typeStats),
		TotalSize:   0,
		TotalSizeKV: 0,
	}
	cr := &countingReader{wrappedReader: file}
	handler := func(_ *fsm.SnapshotHeader, msg structs.MessageType, dec *codec.Decoder) error {
		name := msg.String()
		s := info.Stats[msg]
		if s.Name == "" {
			s.Name = name
		}

		var val interface{}
		if err := dec.Decode(&val); err != nil {
			return fmt.Errorf("failed to decode msg type %v, error %w", name, err)
		}

		size := cr.read - info.TotalSize
		s.Sum += size
		s.Count++
		info.TotalSize = cr.read
		info.Stats[msg] = s

		return c.kvEnhance(s.Name, val, size, &info)
	}
	if err := fsm.ReadSnapshot(cr, handler); err != nil {
		return info, err
	}
	return info, nil
}

// kvEnhance adds the size of a KV entry to the KV stats. It does nothing when
// the -kvdetails flag is not set or when the item is not a KV entry. It
// returns an error when the KV entry does not have the expected structure.
func (c *cmd) kvEnhance(keyType string, val interface{}, size int, info *SnapshotInfo) error {
	if !c.kvDetails || keyType != "KVS" {
		return nil
	}

	// The decoder returns a generic map. Only the "Key" field is necessary.
	keyVal, ok := val.(map[string]interface{})
	if !ok {
		return fmt.Errorf("unexpected KVS entry of type %T", val)
	}
	rawKey, ok := keyVal["Key"]
	if !ok {
		return nil
	}
	key, ok := rawKey.(string)
	if !ok {
		return fmt.Errorf("unexpected KVS key of type %T", rawKey)
	}

	// When the operator gives a filter, skip each key that does not match.
	if c.kvFilter != "" && !strings.HasPrefix(key, c.kvFilter) {
		return nil
	}

	// The key can have fewer parts than the depth.
	split := strings.Split(key, "/")
	actualDepth := max(min(c.kvDepth, len(split)), 0)
	prefix := strings.Join(split[0:actualDepth], "/")
	kvs := info.StatsKV[prefix]
	if kvs.Name == "" {
		kvs.Name = prefix
	}

	kvs.Sum += size
	kvs.Count++
	info.TotalSizeKV += size
	info.StatsKV[prefix] = kvs
	return nil
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Displays information about an OpenMiso snapshot file"

const help = `
Usage: miso snapshot inspect [options] FILE

  Displays information about a snapshot file on disk.

  To inspect the file "backup.snap":

    $ miso snapshot inspect backup.snap
  
  For a full list of options and examples, please see the OpenMiso documentation.
`
