// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package exec implements the `miso exec` command. The command runs a command
// on remote nodes through the KV store and a user event.
package exec

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the `miso exec` command. The command stops when shutdownCh
// closes.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	c := &cmd{UI: ui, shutdownCh: shutdownCh}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	shutdownCh <-chan struct{}
	conf       rExecConf
	apiclient  *api.Client
	sessionID  string
	stopCh     chan struct{}
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.conf.node, "node", "",
		"Regular expression to filter on node names.")
	c.flags.StringVar(&c.conf.service, "service", "",
		"Regular expression to filter on service instances.")
	c.flags.StringVar(&c.conf.tag, "tag", "",
		"Regular expression to filter on service tags. Must be used with -service.")
	c.flags.StringVar(&c.conf.prefix, "prefix", rExecPrefix,
		"Prefix in the KV store to use for request data.")
	c.flags.BoolVar(&c.conf.shell, "shell", true,
		"Use a shell to run the command.")
	c.flags.DurationVar(&c.conf.wait, "wait", rExecQuietWait,
		"Period to wait with no responses before terminating execution.")
	c.flags.DurationVar(&c.conf.replWait, "wait-repl", rExecReplicationWait,
		"Period to wait for replication before firing event. This is an optimization to allow stale reads to be performed.")
	c.flags.BoolVar(&c.conf.verbose, "verbose", false,
		"Enables verbose output.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run runs the command with the given arguments and returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if !c.readCommand() {
		return 1
	}
	if !c.conf.checkFilters(c.UI) {
		return 1
	}
	if !c.connect() {
		return 1
	}

	// Create the job spec
	spec, err := c.makeRExecSpec()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to create job spec: %s", err))
		return 1
	}
	return c.runJob(spec)
}

// readCommand sets the command, the arguments or the script of the job. It
// shows an error and returns false if it fails.
func (c *cmd) readCommand() bool {
	// Join the arguments into one command.
	c.conf.cmd = strings.Join(c.flags.Args(), " ")

	switch {
	case c.conf.cmd == "-":
		// The command "-" tells the command to read a script from stdin.
		if !c.readScript() {
			return false
		}
	case !c.conf.shell:
		c.conf.cmd = ""
		c.conf.args = c.flags.Args()
	}

	// Make sure that there is a command or a script.
	if c.conf.cmd == "" && len(c.conf.script) == 0 && len(c.conf.args) == 0 {
		c.UI.Error("Must specify a command to execute")
		c.UI.Error("")
		c.UI.Error(c.Help())
		return false
	}
	return true
}

// readScript reads the script of the job from stdin. It shows an error and
// returns false if it fails.
func (c *cmd) readScript() bool {
	if !c.conf.shell {
		c.UI.Error("Cannot configure -shell=false when reading from stdin")
		return false
	}

	c.conf.cmd = ""
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, os.Stdin); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to read stdin: %v", err))
		c.UI.Error("")
		c.UI.Error(c.Help())
		return false
	}
	c.conf.script = buf.Bytes()
	return true
}

// connect makes the API client and reads the configuration of the agent. It
// shows an error and returns false if it fails.
func (c *cmd) connect() bool {
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return false
	}
	info, err := client.Agent().Self()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return false
	}
	c.apiclient = client

	// Find out if the job runs in a foreign datacenter.
	if c.http.Datacenter() == "" || c.http.Datacenter() == info["Config"]["Datacenter"] {
		return true
	}
	if c.conf.verbose {
		c.UI.Info("Remote exec in foreign datacenter, using Session TTL")
	}
	localDC, okDC := info["Config"]["Datacenter"].(string)
	localNode, okNode := info["Config"]["NodeName"].(string)
	if !okDC || !okNode {
		c.UI.Error("Error querying OpenMiso agent: the agent configuration has no datacenter or node name")
		return false
	}
	c.conf.foreignDC = true
	c.conf.localDC = localDC
	c.conf.localNode = localNode
	return true
}

// runJob runs the job. It creates the session, uploads the job, fires the
// event and waits for the results. Before it returns, it destroys the data of
// the job and the session.
func (c *cmd) runJob(spec []byte) int {
	var err error
	c.sessionID, err = c.createSession()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to create session: %s", err))
		return 1
	}
	defer c.cleanupSession()
	if c.conf.verbose {
		c.UI.Info(fmt.Sprintf("Created remote execution session: %s", c.sessionID))
	}

	// Upload the payload
	err = c.uploadPayload(spec)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to create job file: %s", err))
		return 1
	}
	defer c.cleanupData()
	if c.conf.verbose {
		c.UI.Info("Uploaded remote execution spec")
	}

	// Wait for the replication. Then the agents that get the event can read
	// the job file with a stale read. If the stale read fails, the agents do
	// a consistent read. So the wait only makes the job faster.
	timer := time.NewTimer(c.conf.replWait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-c.shutdownCh:
		return 1
	}

	// Fire the event
	id, err := c.fireEvent()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to fire event: %s", err))
		return 1
	}
	if c.conf.verbose {
		c.UI.Info(fmt.Sprintf("Fired remote execution event: %s", id))
	}

	// Wait for the end of the job.
	return c.waitForJob()
}

// cleanupSession destroys the session at the end of the command.
func (c *cmd) cleanupSession() {
	_ = c.destroySession() //nolint:errcheck // the session has a TTL, so the servers remove it after a failed destroy. semscope: allow(NASA-P10-07) the session has a TTL, so the servers remove it after a failed destroy.
}

// cleanupData deletes the data of the job at the end of the command.
func (c *cmd) cleanupData() {
	_ = c.destroyData() //nolint:errcheck // the session has the delete behavior, so the servers delete its keys when the session ends. semscope: allow(NASA-P10-07) the servers delete the keys of the session when the session ends.
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Executes a command on OpenMiso nodes"

const help = `
Usage: miso exec [options] [-|command...]

  Evaluates a command on remote OpenMiso nodes. The nodes responding can
  be filtered using regular expressions on node name, service, and tag
  definitions. If a command is '-', stdin will be read until EOF
  and used as a script input.
`

// jobState is the state of a job while waitForJob waits for its results.
type jobState int

const (
	// jobRunning tells that the job continues.
	jobRunning jobState = iota

	// jobDone tells that no node sent a result in the quiet period.
	jobDone

	// jobAborted tells that a read failed or that a shutdown occurred.
	jobAborted
)

// jobWait holds the counters of waitForJob.
type jobWait struct {
	target    *TargetedUI
	start     time.Time
	ackCount  int
	exitCount int
	badExit   int
}

// waitForJob reads the results of the job until the job ends. It returns the
// exit code of the command.
func (c *cmd) waitForJob() int {
	// Run also destroys the session. This function destroys the session
	// before Run deletes the data of the job. Then no agent can upload data
	// after the delete, because the agent cannot get the lock on its keys.
	defer c.cleanupSession()
	s := newResultStreams()
	defer close(s.doneCh)
	go c.streamResults(s)

	w := &jobWait{target: &TargetedUI{UI: c.UI}, start: time.Now()}
	state := jobRunning
	for state == jobRunning {
		state = c.waitEvent(s, w)
	}

	if state == jobAborted {
		return 1
	}
	if w.badExit > 0 {
		return 2
	}
	return 0
}

// waitEvent waits for one event of the job and handles it. It returns the
// state of the job after the event.
func (c *cmd) waitEvent(s *resultStreams, w *jobWait) jobState {
	// Wait longer if some nodes did not finish the job.
	waitIntv := c.conf.wait
	if w.ackCount > w.exitCount {
		waitIntv *= 2
	}
	timer := time.NewTimer(waitIntv)
	defer timer.Stop()

	select {
	case e := <-s.ackCh:
		w.ackCount++
		c.verboseInfo(w.target, e.Node, "acknowledged")
	case h := <-s.heartCh:
		c.verboseInfo(w.target, h.Node, "heartbeat received")
	case e := <-s.outputCh:
		w.target.Target = e.Node
		w.target.Output(string(e.Output))
	case e := <-s.exitCh:
		w.exitCount++
		w.target.Target = e.Node
		w.target.Info(fmt.Sprintf("finished with exit code %d", e.Code))
		if e.Code != 0 {
			w.badExit++
		}
	case <-timer.C:
		c.showSummary(w)
		return jobDone
	case <-s.errCh:
		return jobAborted
	case <-c.shutdownCh:
		return jobAborted
	}
	return jobRunning
}

// verboseInfo shows the message for the node in the verbose mode.
func (c *cmd) verboseInfo(target *TargetedUI, node, message string) {
	if !c.conf.verbose {
		return
	}
	target.Target = node
	target.Info(message)
}

// showSummary shows the counts of the nodes at the end of the job. A node that
// acknowledged the job but did not exit counts as a bad exit.
func (c *cmd) showSummary(w *jobWait) {
	c.UI.Info(fmt.Sprintf("%d / %d node(s) completed / acknowledged", w.exitCount, w.ackCount))
	if c.conf.verbose {
		c.UI.Info(fmt.Sprintf("Completed in %0.2f seconds",
			float64(time.Since(w.start))/float64(time.Second)))
	}
	if w.exitCount < w.ackCount {
		w.badExit++
	}
}

// resultStreams holds the channels from streamResults to waitForJob.
type resultStreams struct {
	doneCh   chan struct{}
	ackCh    chan rExecAck
	heartCh  chan rExecHeart
	outputCh chan rExecOutput
	exitCh   chan rExecExit
	errCh    chan struct{}
}

// newResultStreams makes the channels for streamResults.
func newResultStreams() *resultStreams {
	return &resultStreams{
		doneCh:   make(chan struct{}),
		ackCh:    make(chan rExecAck, 128),
		heartCh:  make(chan rExecHeart, 128),
		outputCh: make(chan rExecOutput, 128),
		exitCh:   make(chan rExecExit, 128),
		errCh:    make(chan struct{}, 1),
	}
}

// done returns true after waitForJob closes doneCh.
func (s *resultStreams) done() bool {
	select {
	case <-s.doneCh:
		return true
	default:
		return false
	}
}

// signalErr tells waitForJob that a read failed.
func (s *resultStreams) signalErr() {
	select {
	case s.errCh <- struct{}{}:
	default:
	}
}

// streamResults does blocked queries on the KV store and sends the events of
// the job to waitForJob. It stops when doneCh closes or when a read fails.
func (c *cmd) streamResults(s *resultStreams) {
	kv := c.apiclient.KV()
	opts := api.QueryOptions{WaitTime: c.conf.wait}
	dir := path.Join(c.conf.prefix, c.sessionID) + "/"
	seen := make(map[string]struct{})

	for !s.done() {
		// Wait for new keys.
		keys, qm, err := kv.Keys(dir, "", &opts)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Failed to read results: %s", err))
			s.signalErr()
			return
		}

		// Do nothing if the index did not change.
		if qm.LastIndex == opts.WaitIndex {
			continue
		}
		opts.WaitIndex = qm.LastIndex

		// Handle each key one time only.
		for _, key := range keys {
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			c.handleKey(kv, dir, key, s)
		}
	}
}

// handleKey sends the event of the key full to waitForJob. The key is in the
// directory dir of the job.
func (c *cmd) handleKey(kv *api.KV, dir, full string, s *resultStreams) {
	key := strings.TrimPrefix(full, dir)
	switch {
	case key == rExecFileName:
		return
	case strings.HasSuffix(key, rExecAckSuffix):
		s.ackCh <- rExecAck{Node: strings.TrimSuffix(key, rExecAckSuffix)}
	case strings.HasSuffix(key, rExecExitSuffix):
		c.handleExit(kv, full, key, s)
	case strings.Contains(key, rExecOutputDivider):
		c.handleOutput(kv, full, key, s)
	default:
		c.UI.Error(fmt.Sprintf("Unknown key '%s', ignoring.", key))
	}
}

// handleExit reads the exit code of a node and sends it to waitForJob.
func (c *cmd) handleExit(kv *api.KV, full, key string, s *resultStreams) {
	pair, ok := c.readKey(kv, full)
	if !ok {
		return
	}
	code, err := strconv.ParseInt(string(pair.Value), 10, 32)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to parse exit code '%s': %v", pair.Value, err))
		return
	}
	s.exitCh <- rExecExit{
		Node: strings.TrimSuffix(key, rExecExitSuffix),
		Code: int(code),
	}
}

// handleOutput reads a part of the output of a node and sends it to
// waitForJob. An empty part is a heartbeat.
func (c *cmd) handleOutput(kv *api.KV, full, key string, s *resultStreams) {
	pair, ok := c.readKey(kv, full)
	if !ok {
		return
	}
	node := key[:strings.LastIndex(key, rExecOutputDivider)]
	if len(pair.Value) == 0 {
		s.heartCh <- rExecHeart{Node: node}
		return
	}
	s.outputCh <- rExecOutput{Node: node, Output: pair.Value}
}

// readKey reads the key full. It shows an error and returns false if the read
// fails or if the key does not exist.
func (c *cmd) readKey(kv *api.KV, full string) (*api.KVPair, bool) {
	pair, _, err := kv.Get(full, nil)
	if err != nil || pair == nil {
		c.UI.Error(fmt.Sprintf("Failed to read key '%s': %v", full, err))
		return nil, false
	}
	return pair, true
}

// createSession creates a session for the command. It also starts the
// renewal of the session.
func (c *cmd) createSession() (string, error) {
	var id string
	var err error
	if c.conf.foreignDC {
		id, err = c.createSessionForeign()
	} else {
		id, err = c.createSessionLocal()
	}
	if err == nil {
		c.stopCh = make(chan struct{})
		go c.renewSession(id, c.stopCh)
	}
	return id, err
}

// createSessionLocal creates a session in the local datacenter. The local
// agent can create this session.
func (c *cmd) createSessionLocal() (string, error) {
	session := c.apiclient.Session()
	se := api.SessionEntry{
		Name:     "Remote Exec",
		Behavior: api.SessionBehaviorDelete,
		TTL:      rExecTTL,
	}
	id, _, err := session.Create(&se, nil)
	return id, err
}

// createSessionForeign creates a session in a foreign datacenter. The local
// agent cannot create this session. So the session uses a server node of
// the remote datacenter.
func (c *cmd) createSessionForeign() (string, error) {
	// Find a remote node for the session.
	health := c.apiclient.Health()
	services, _, err := health.Service("miso", "", true, nil)
	if err != nil {
		return "", fmt.Errorf("failed to find an OpenMiso server in the remote datacenter: %w", err)
	}
	if len(services) == 0 {
		return "", errors.New("failed to find an OpenMiso server in the remote datacenter")
	}
	node := services[0].Node.Node
	if c.conf.verbose {
		c.UI.Info(fmt.Sprintf("Binding session to remote node %s@%s", node, c.http.Datacenter()))
	}

	session := c.apiclient.Session()
	se := api.SessionEntry{
		Name:     fmt.Sprintf("Remote Exec via %s@%s", c.conf.localNode, c.conf.localDC),
		Node:     node,
		Checks:   []string{},
		Behavior: api.SessionBehaviorDelete,
		TTL:      rExecTTL,
	}
	id, _, err := session.CreateNoChecks(&se, nil)
	return id, err
}

// renewSession renews the TTL of the session at an interval. It stops when
// stopCh closes or when a renewal fails. A session in a foreign datacenter
// needs the renewal, because it has no health checks.
func (c *cmd) renewSession(id string, stopCh chan struct{}) {
	session := c.apiclient.Session()
	// semscope: allow(NASA-P10-02) the loop runs until stopCh closes or a renewal fails.
	for {
		select {
		case <-time.After(rExecRenewInterval):
			_, _, err := session.Renew(id, nil)
			if err != nil {
				c.UI.Error(fmt.Sprintf("Session renew failed: %v", err))
				return
			}
		case <-stopCh:
			return
		}
	}
}

// destroySession stops the renewal and destroys the session.
func (c *cmd) destroySession() error {
	// Stop the renewal of the session.
	if c.stopCh != nil {
		close(c.stopCh)
		c.stopCh = nil
	}

	// Destroy the session.
	session := c.apiclient.Session()
	_, err := session.Destroy(c.sessionID, nil)
	return err
}

// makeRExecSpec makes the serialized job specification. The agents read this
// specification to know what to do.
func (c *cmd) makeRExecSpec() ([]byte, error) {
	spec := &rExecSpec{
		Command: c.conf.cmd,
		Args:    c.conf.args,
		Script:  c.conf.script,
		Wait:    c.conf.wait,
	}
	return json.Marshal(spec)
}

// uploadPayload writes the job specification to the KV store. The session
// holds the key.
func (c *cmd) uploadPayload(payload []byte) error {
	kv := c.apiclient.KV()
	pair := api.KVPair{
		Key:     path.Join(c.conf.prefix, c.sessionID, rExecFileName),
		Value:   payload,
		Session: c.sessionID,
	}
	ok, _, err := kv.Acquire(&pair, nil)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("failed to acquire key %s", pair.Key)
	}
	return nil
}

// destroyData deletes all the data of the job. It deletes the data directory
// of the job recursively.
func (c *cmd) destroyData() error {
	kv := c.apiclient.KV()
	dir := path.Join(c.conf.prefix, c.sessionID)
	_, err := kv.DeleteTree(dir, nil)
	return err
}

// fireEvent fires the event that tells the nodes about the job. It returns
// the ID of the event.
func (c *cmd) fireEvent() (string, error) {
	// Create the user event payload
	msg := &rExecEvent{
		Prefix:  c.conf.prefix,
		Session: c.sessionID,
	}
	buf, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}

	// Format the user event
	event := c.apiclient.Event()
	params := &api.UserEvent{
		Name:          "_rexec",
		Payload:       buf,
		NodeFilter:    c.conf.node,
		ServiceFilter: c.conf.service,
		TagFilter:     c.conf.tag,
	}

	// Fire the event
	id, _, err := event.Fire(params, nil)
	return id, err
}

const (
	// rExecPrefix is the prefix in the KV store used to
	// store the remote exec data
	rExecPrefix = "_rexec"

	// rExecFileName is the name of the file we append to
	// the path, e.g. _rexec/session_id/job
	rExecFileName = "job"

	// rExecAckSuffix is the suffix of the key that a node writes when it gets the job.
	rExecAckSuffix = "/ack"

	// rExecExitSuffix is the suffix of the key of an exit code.
	rExecExitSuffix = "/exit"

	// rExecOutputDivider separates the node name from the output part in a key.
	rExecOutputDivider = "/out/"

	// rExecReplicationWait is the default time to wait for the replication.
	rExecReplicationWait = 200 * time.Millisecond

	// rExecQuietWait is the default quiet period. If no node sends a result
	// in this period, the command stops the wait.
	rExecQuietWait = 2 * time.Second

	// rExecTTL is the TTL of the session.
	rExecTTL = "15s"

	// rExecRenewInterval is the interval between two renewals of the
	// session.
	rExecRenewInterval = 5 * time.Second
)

// rExecConf holds the configuration of the command.
type rExecConf struct {
	prefix string
	shell  bool

	foreignDC bool
	localDC   string
	localNode string

	node    string
	service string
	tag     string

	wait     time.Duration
	replWait time.Duration

	cmd    string
	args   []string
	script []byte

	verbose bool
}

// checkFilters checks the filters of the configuration. It shows an error and
// returns false if a filter is not correct.
func (conf *rExecConf) checkFilters(ui cli.Ui) bool {
	filters := []struct {
		name  string
		value string
	}{
		{"node", conf.node},
		{"service", conf.service},
		{"tag", conf.tag},
	}
	for _, f := range filters {
		if f.value == "" {
			continue
		}
		if _, err := regexp.Compile(f.value); err != nil {
			ui.Error(fmt.Sprintf("Failed to compile %s filter regexp: %v", f.name, err))
			return false
		}
	}
	if conf.tag != "" && conf.service == "" {
		ui.Error("Cannot provide tag filter without service filter.")
		return false
	}
	return true
}

// rExecEvent is the payload of the user event that starts the job.
type rExecEvent struct {
	Prefix  string
	Session string
}

// rExecSpec is the job file. It holds the parameters of the remote command.
type rExecSpec struct {
	// Command is a single command for the shell.
	Command string `json:",omitempty"`

	// Args is the list of arguments of a subprocess. No shell runs them.
	Args []string `json:",omitempty"`

	// Script is a script. The agent writes it to a file and runs the file.
	Script []byte `json:",omitempty"`

	// Wait is the quiet period. After this period with no output, the job stops.
	Wait time.Duration
}

// rExecAck tells that a node acknowledged the job.
type rExecAck struct {
	Node string
}

// rExecHeart is a heartbeat of a node.
type rExecHeart struct {
	Node string
}

// rExecOutput is a part of the output of a node.
type rExecOutput struct {
	Node   string
	Output []byte
}

// rExecExit is the exit code of a node.
type rExecExit struct {
	Node string
	Code int
}

// TargetedUI wraps a different UI and adds the name of the target to each
// line. Info, Error and Ask lines start with an arrow and the target name.
// Output lines start with spaces instead of the arrow, so that they align
// with the other lines.
type TargetedUI struct {
	Target string
	UI     cli.Ui
}

// Ask asks the query with the target prefix and returns the answer.
func (u *TargetedUI) Ask(query string) (string, error) {
	return u.UI.Ask(u.prefixLines(true, query))
}

// Info shows the message with the target prefix.
func (u *TargetedUI) Info(message string) {
	u.UI.Info(u.prefixLines(true, message))
}

// Output shows the message with the target name and no arrow.
func (u *TargetedUI) Output(message string) {
	u.UI.Output(u.prefixLines(false, message))
}

// Error shows the error message with the target prefix.
func (u *TargetedUI) Error(message string) {
	u.UI.Error(u.prefixLines(true, message))
}

func (u *TargetedUI) prefixLines(arrow bool, message string) string {
	arrowText := "==>"
	if !arrow {
		arrowText = strings.Repeat(" ", len(arrowText))
	}

	var result bytes.Buffer

	for _, line := range strings.Split(message, "\n") {
		fmt.Fprintf(&result, "%s %s: %s\n", arrowText, u.Target, line)
	}

	return strings.TrimRightFunc(result.String(), unicode.IsSpace)
}
