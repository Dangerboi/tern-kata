package model

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// The Config Page is a Lettered Page: it lists tern-kata's config files on this machine, each with whether it exists, whether it
// loads (the loader's own error when it does not), a one-line summary of what it holds and, for a file outside tern-kata's config
// folder, its path. It is read again on every entry and acts on no Project, so it has no reset rule.

// SwitchDocbank asks to move the default kata daemon's old pinned Docbank setup to kata's local one.
type SwitchDocbank struct{}

func (SwitchDocbank) cmd() {}

// DocbankSwitched answers SwitchDocbank. Err carries kata's error line, or why the file could not be changed, and says when
// config.toml was not restored; the rows are not read again then.
type DocbankSwitched struct{ Err error }

func (DocbankSwitched) msg() {}

type ConfigFileKey string

const (
	ConfigLanes   ConfigFileKey = "lanes"
	ConfigFilters ConfigFileKey = "filters"
	ConfigViews   ConfigFileKey = "views"
	ConfigSeen    ConfigFileKey = "seen"
	ConfigWorker  ConfigFileKey = "worker"
	ConfigAgent   ConfigFileKey = "agent"
	ConfigKata    ConfigFileKey = "kata"
	// ConfigDocbank is the Docbank row: the [docbank] section of the default kata daemon's config.toml, which is its path.
	ConfigDocbank ConfigFileKey = "docbank"
	// ConfigEmbeddings is the Search by meaning row: the connected daemon's embeddings status, not a file, so it has no path.
	ConfigEmbeddings ConfigFileKey = "embeddings"
)

// ConfigFileStatus is whether a config file exists and loads. The zero value is a file that does not exist.
type ConfigFileStatus uint8

const (
	ConfigMissing ConfigFileStatus = iota
	ConfigLoads
	ConfigBroken
)

// ConfigAction is something a row offers beyond being read: the Page's keys for it.
type ConfigAction string

const (
	// ConfigOpen is enter: the card or Page that already edits the file.
	ConfigOpen ConfigAction = "open"
	// ConfigEdit is e: the file in $EDITOR.
	ConfigEdit ConfigAction = "edit"
	// ConfigSwitchDocbank is s: the old pinned Docbank setup becomes kata's local one. Only the Docbank row in that form has it.
	ConfigSwitchDocbank ConfigAction = "switch"
	// ConfigTurnOn is s: the Search by meaning card asks to turn search by meaning on. Only the Search by meaning row has it, and
	// only while kata would take a turn-on from this account.
	ConfigTurnOn ConfigAction = "turn-on"
	// ConfigRestart is r: the Search by meaning card asks to restart the kata daemon. Only the Search by meaning row has it, and only
	// while kata owes a restart and the daemon is local or kata offers its restart route.
	ConfigRestart ConfigAction = "restart"
)

type ConfigFile struct {
	Key     ConfigFileKey
	Title   string
	Path    string
	Status  ConfigFileStatus
	Err     string
	Summary string
	// Probe is what kata's Docbank probe said, drawn under Summary: only the Docbank row has it, and "" adds nothing.
	Probe   string
	Actions []ConfigAction
	// Text is the file's text as read, "" when it is missing: the base an edit of the file must still find on disk. Only the
	// agent.toml row has it.
	Text string
	// Starter is the commented text an edit starts from when the file is missing or blank. Only the agent.toml row has it.
	Starter string
}

func (f ConfigFile) Has(action ConfigAction) bool { return slices.Contains(f.Actions, action) }

// StatusWords is the one word beside the row's title: "ok", "broken" or "not created". The Search by meaning row is no file and
// has none.
func (f ConfigFile) StatusWords() string {
	if f.Key == ConfigEmbeddings {
		return ""
	}
	switch f.Status {
	case ConfigLoads:
		return "ok"
	case ConfigBroken:
		return "broken"
	}
	return "not created"
}

// ShownPath is the path the row draws under its summary: only one outside folder, since the Page's heading names the folder once.
func (f ConfigFile) ShownPath(folder string) string {
	if f.Path == "" || folder != "" && strings.HasPrefix(f.Path, folder+string(filepath.Separator)) {
		return ""
	}
	return f.Path
}

// LoadConfigFiles asks for every row in one read. Request numbers the asks: an answer to an older one is dropped.
type LoadConfigFiles struct {
	Request int64
}

func (LoadConfigFiles) cmd() {}

// ConfigFilesLoaded answers LoadConfigFiles. Folder is tern-kata's config folder. Err says the folder could not be found, and the
// answer then holds no rows; a file that does not load is a row of its own with its error.
type ConfigFilesLoaded struct {
	Request int64
	Folder  string
	// Home is the user's home folder, "" when it is not known: a path under it is drawn with a leading "~".
	Home  string
	Files []ConfigFile
	Err   error
}

func (ConfigFilesLoaded) msg() {}

// LoadDocbankProbe asks the default kata daemon whether Docbank answers and accepts its key. It is its own read, apart from
// LoadConfigFiles, so a slow Docbank holds no row. Request numbers the asks: an answer to an older one is dropped.
type LoadDocbankProbe struct {
	Request int64
}

func (LoadDocbankProbe) cmd() {}

// DocbankProbeLoaded answers LoadDocbankProbe. Line is the words for the Docbank row, "" when the daemon is older than the probe,
// does not offer it to this caller, or could not be asked.
type DocbankProbeLoaded struct {
	Request int64
	Line    string
}

func (DocbankProbeLoaded) msg() {}

const AgentDraftUID = "agent-config-draft"

// ErrAgentConfigChanged is SaveAgentConfig finding agent.toml no longer as the edit began: nothing was written.
var ErrAgentConfigChanged = errors.New("agent.toml changed while you edited it")

// SaveAgentConfig asks for Text to replace agent.toml: it is written only if it passes the checks an agent start applies, and only
// while the file's text is still Base, the text the edit began from ("" for a missing file).
type SaveAgentConfig struct{ Text, Base string }

func (SaveAgentConfig) cmd() {}

// AgentConfigSaved answers SaveAgentConfig with the text sent. Err is the refusal naming the problem, or ErrAgentConfigChanged;
// nothing was written then.
type AgentConfigSaved struct {
	Text string
	Err  error
}

func (AgentConfigSaved) msg() {}

type ConfigActMsg struct {
	Key    ConfigFileKey
	Action ConfigAction
}

func (ConfigActMsg) msg() {}

type ConfigPageState struct {
	Loading bool
	Err     error
	Folder  string
	Home    string
	Files   []ConfigFile
	Cursor  int
	// AskSwitch says the question of the Docbank switch is shown; Switching says the switch is out, and s waits for its answer.
	AskSwitch, Switching bool
	// Saving says an agent.toml save is out; e waits for its answer.
	Saving bool
	// EditBase is agent.toml's text when the editor opened; EditText is the text a refused or unsaved edit left, which the next e
	// starts from, "" when there is none.
	EditBase, EditText string
	// Message is what the last switch said, shown under the list; MessageErr says it is a failure.
	Message    string
	MessageErr bool
	reads      Latest
	// probes numbers the Docbank probe reads; probe is the words the last answer gave, put on the Docbank row at every listing
	// until a switch or leaving the Page drops it.
	probes Latest
	probe  string
}

func (m Model) OnConfig() bool { return m.Page == PageConfig }

var configMode = sidebarMode(ModeConfig)

func enterConfig(m Model) (Model, []Cmd) {
	c := ConfigPageState{reads: m.ConfigPage.reads, probes: m.ConfigPage.probes, Loading: true, Switching: m.ConfigPage.Switching}
	if c.Switching {
		c.Message = Progress("Switching", "Docbank")
	}
	m.ConfigPage = c
	load := LoadConfigFiles{Request: m.ConfigPage.reads.Ask()}
	status := askEmbeddings(&m, 0)
	return m, []Cmd{load, askDocbankProbe(&m), status}
}

// clearConfig drops the Page's state but keeps Switching: the switch's answer still comes and is reported. The status read is the
// Pane's, not the Page's, so it stays; a busy answer that comes after the Page is left is not read again unless the card shows it.
func clearConfig(m Model) Model {
	m.ConfigPage = ConfigPageState{reads: m.ConfigPage.reads.Discarded(), probes: m.ConfigPage.probes.Discarded(), Switching: m.ConfigPage.Switching}
	return m
}

func updateConfig(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case ConfigActMsg:
		m, cmds := configClicked(m, msg)
		return m, cmds, true
	case DraftEditorClosed:
		return agentEditorClosed(m, msg)
	case DocbankSwitched:
		m, cmds := docbankSwitched(m, msg)
		return m, cmds, true
	case AgentConfigSaved:
		m, cmds := agentConfigSaved(m, msg)
		return m, cmds, true
	}
	if msg, ok := msg.(DocbankProbeLoaded); ok {
		if m.ConfigPage.probes.IsCurrent(msg.Request) {
			m.ConfigPage.probe = msg.Line
			// The answer may come before the rows, or after a failed read of them; it is kept, and setFiles puts it on the
			// Docbank row once there are rows. It never makes a row of its own.
			m.ConfigPage.relist(m.Embeddings)
		}
		return m, nil, true
	}
	loaded, ok := msg.(ConfigFilesLoaded)
	if !ok {
		return m, nil, false
	}
	c := &m.ConfigPage
	if !c.reads.IsCurrent(loaded.Request) {
		return m, nil, true
	}
	c.Loading, c.Err = false, loaded.Err
	if loaded.Err != nil {
		return m, nil, true
	}
	c.Folder, c.Home = loaded.Folder, loaded.Home
	c.setFiles(m.Embeddings, loaded.Files)
	return m, nil, true
}

func moveConfig(m Model, action Action) Model {
	moveCursor(&m.ConfigPage.Cursor, len(m.ConfigPage.Files), action)
	return m
}

func (m Model) SelectedConfigFile() *ConfigFile {
	return rowAt(m.ConfigPage.Files, m.ConfigPage.Cursor)
}

// setFiles lists files and, once the status has been read, the Search by meaning row after the Docbank row. The cursor stays on the
// row it was on.
func (c *ConfigPageState) setFiles(search EmbeddingsSetup, files []ConfigFile) {
	var kept ConfigFileKey
	if f := rowAt(c.Files, c.Cursor); f != nil {
		kept = f.Key
	}
	c.Files = slices.Clone(files)
	if i := slices.IndexFunc(c.Files, func(f ConfigFile) bool { return f.Key == ConfigDocbank }); i >= 0 {
		c.Files[i].Probe = c.probe
	}
	if search.Read {
		c.Files = withEmbeddingsRow(c.Files, embeddingsRow(search))
	}
	c.Cursor = max(0, slices.IndexFunc(c.Files, func(f ConfigFile) bool { return f.Key == kept }))
}

// relist lists the rows again, which puts the current probe words on the Docbank row; with no rows there is nothing to list.
func (c *ConfigPageState) relist(search EmbeddingsSetup) {
	if len(c.Files) > 0 {
		c.setFiles(search, c.Files)
	}
}

// Count is how many rows the Page lists, the Search by meaning row included: the heading's number.
func (c ConfigPageState) Count() int { return len(c.Files) }

// Summary is the folder the config files live in, which the heading names once; the home folder reads as "~".
func (c ConfigPageState) Summary() string { return c.Short(oneLine(c.Folder)) }

// Short is path with the home folder written as "~".
func (c ConfigPageState) Short(path string) string {
	if c.Home != "" && (path == c.Home || strings.HasPrefix(path, c.Home+string(filepath.Separator))) {
		return "~" + path[len(c.Home):]
	}
	return path
}

type ConfigNotice struct {
	Text string
	Err  bool
}

// Notice is what stands in place of the list: loading, or the config folder that could not be found; false when the list is shown.
func (c ConfigPageState) Notice() (ConfigNotice, bool) {
	switch {
	case c.Loading:
		return ConfigNotice{Text: Progress("Loading", "config")}, true
	case c.Err != nil:
		return ConfigNotice{Text: Cannot("find", "tern-kata's config folder", c.Err), Err: true}, true
	}
	return ConfigNotice{}, false
}

func configOpenLabel(m Model) string {
	if f := m.SelectedConfigFile(); f != nil {
		return ConfigActionLabel(*f, ConfigOpen)
	}
	return "Open"
}

// ConfigActionLabel is the words of the selected row's action, as the footer and the row's button say them: a verb and the thing
// it reaches, in sentence case.
func ConfigActionLabel(f ConfigFile, action ConfigAction) string {
	switch action {
	case ConfigEdit:
		return "Edit " + f.Title
	case ConfigSwitchDocbank:
		return "Switch to local Docbank"
	case ConfigTurnOn:
		return "Turn on"
	case ConfigRestart:
		return "Restart kata daemon…"
	}
	switch f.Key {
	case ConfigLanes:
		return "Open Lanes"
	case ConfigFilters:
		return "Open filters"
	case ConfigViews:
		return "Open Saved views"
	case ConfigSeen:
		return "Open Runs"
	case ConfigWorker:
		return "Open worker"
	case ConfigKata:
		return "Open Daemons"
	}
	return "Open"
}

// selectedConfigOffers builds the condition of an entry that is on offer while the selected row has action.
func selectedConfigOffers(action ConfigAction) func(Model) bool {
	return func(m Model) bool {
		f := m.SelectedConfigFile()
		return f != nil && f.Has(action)
	}
}

// openConfigFile is enter: the card or Page that already edits the selected file, entered the way its own key would enter it. The
// Config Page is left first by the Page switch, so a refusal (no Project) is the target Page's own and no card opens.
func openConfigFile(m Model) (Model, []Cmd) {
	f := m.SelectedConfigFile()
	if f == nil || !f.Has(ConfigOpen) {
		return m, nil
	}
	switch f.Key {
	case ConfigLanes:
		m, cmds := showPage(PageBoard)(m)
		m.lanesWanted = m.OnBoard()
		return m, cmds
	case ConfigFilters:
		m, cmds := showPage(PageIssues)(m)
		if m.Page == PageIssues {
			m = openFilterForm(m)
		}
		return m, cmds
	case ConfigViews:
		m, cmds := letteredBack(m)
		if m.OnConfig() {
			return m, cmds
		}
		m, more := openMenuLevel(m, MenuViews)
		return m, append(cmds, more...)
	case ConfigSeen:
		return showPage(PageRuns)(m)
	case ConfigWorker:
		m, cmds := showPage(PageJobs)(m)
		if m.OnJobs() {
			var more []Cmd
			m, more = openWorkerCard(m)
			cmds = append(cmds, more...)
		}
		return m, cmds
	case ConfigKata:
		return showPage(PageDaemons)(m)
	case ConfigEmbeddings:
		return openEmbeddingsCard(m)
	}
	return m, nil
}

// configClicked is a click on a row's action: the cursor goes to the row and the action runs as its key would.
func configClicked(m Model, msg ConfigActMsg) (Model, []Cmd) {
	if !m.OnConfig() || m.CurrentMode() != ModeConfig {
		return m, nil
	}
	i := slices.IndexFunc(m.ConfigPage.Files, func(f ConfigFile) bool { return f.Key == msg.Key })
	if i < 0 || !m.ConfigPage.Files[i].Has(msg.Action) {
		return m, nil
	}
	m.ConfigPage.Cursor = i
	switch msg.Action {
	case ConfigEdit:
		return editAgentConfig(m)
	case ConfigSwitchDocbank:
		return askSwitchDocbank(m)
	case ConfigTurnOn:
		return turnOnEmbeddings(m)
	case ConfigRestart:
		return openEmbeddingsCard(m)
	}
	return openConfigFile(m)
}

// agentEditStart is the text the editor is given: the refused or unsaved edit when there is one, else the file, else the starter.
func (m Model) agentEditStart() string {
	if m.ConfigPage.EditText != "" {
		return m.ConfigPage.EditText
	}
	f := m.SelectedConfigFile()
	switch {
	case f == nil:
		return ""
	case strings.TrimSpace(f.Text) == "":
		return f.Starter
	}
	return f.Text
}

// editAgentConfig is e on the agent.toml row: the file opens in $EDITOR, from the starter when there is none. It is ignored while a
// save is out.
func editAgentConfig(m Model) (Model, []Cmd) {
	f := m.SelectedConfigFile()
	c := &m.ConfigPage
	if f == nil || !f.Has(ConfigEdit) || c.Saving {
		return m, nil
	}
	c.EditBase, c.Message, c.MessageErr = f.Text, "", false
	return m, []Cmd{OpenDraftEditor{UID: AgentDraftUID, Text: m.agentEditStart(), Suffix: ".toml"}}
}

// agentEditorClosed takes the text back from $EDITOR: an unchanged or blank result changes nothing, anything else is sent to be
// checked and written. An editor that could not open is the Page's message.
func agentEditorClosed(m Model, msg DraftEditorClosed) (Model, []Cmd, bool) {
	if msg.UID != AgentDraftUID {
		return m, nil, false
	}
	c := &m.ConfigPage
	if !m.OnConfig() {
		return m, nil, true
	}
	if msg.Err != nil {
		c.Message, c.MessageErr = Cannot("open", "agent.toml", msg.Err), true
		return m, nil, true
	}
	text := normalizeLineBreaks(msg.Text)
	if strings.TrimSpace(text) == "" || text == normalizeLineBreaks(m.agentEditStart()) {
		return m, nil, true
	}
	c.Saving, c.Message, c.MessageErr = true, Progress("Saving", "agent.toml"), false
	return m, []Cmd{SaveAgentConfig{Text: text, Base: c.EditBase}}, true
}

// agentConfigSaved shows what the save did and reads the rows again. A refused text and a text over a changed file are both kept
// for the next e.
func agentConfigSaved(m Model, msg AgentConfigSaved) (Model, []Cmd) {
	c := &m.ConfigPage
	if !m.OnConfig() || !c.Saving {
		return m, nil
	}
	c.Saving = false
	switch {
	case errors.Is(msg.Err, ErrAgentConfigChanged):
		c.EditText, c.MessageErr = msg.Text, true
		c.Message = Cannot("save", "agent.toml", ErrAgentConfigChanged) + " Your text is kept but lacks that change; press " + Key("e") + " to edit it and save it over the file."
		return m, []Cmd{LoadConfigFiles{Request: c.reads.Ask()}}
	case msg.Err != nil:
		c.EditText, c.MessageErr = msg.Text, true
		c.Message = Cannot("save", "agent.toml", msg.Err) + " The file is as it was and your text is kept; press " + Key("e") + " to keep editing."
		return m, nil
	}
	c.EditText, c.MessageErr = "", false
	c.Message = "Saved agent.toml. Agents started from now on use it."
	return m, []Cmd{LoadConfigFiles{Request: c.reads.Ask()}}
}

var configRows = []actionEntry{
	{action: OpenConfigFile, modes: []Mode{ModeConfig}, keys: keys("enter", "enter"), help: "open", label: configOpenLabel, footer: []Mode{ModeConfig}, footerKey: "enter", sheet: []sheetLine{{sheetLettered, 40, "Open the selected file"}}, handle: openConfigFile, when: selectedConfigOffers(ConfigOpen)},
	{action: EditAgentConfig, modes: []Mode{ModeConfig}, keys: keys("e", "e"), help: "edit", label: configEditLabel, footer: []Mode{ModeConfig}, sheet: []sheetLine{{sheetLettered, 42, "Edit agent.toml in your editor"}}, handle: editAgentConfig, when: selectedConfigOffers(ConfigEdit)},
	{action: ConfigSetUp, modes: []Mode{ModeConfig}, keys: keys("s", "s"), help: "set up", label: configSetUpLabel, footer: []Mode{ModeConfig}, sheet: []sheetLine{{sheetLettered, 43, "Set up the selected row"}}, handle: configSetUp, when: selectedConfigSetsUp},
	{action: ConfigRestartDaemon, modes: []Mode{ModeConfig}, keys: keys("r", "r"), help: "restart the kata daemon…", footer: []Mode{ModeConfig}, sheet: []sheetLine{{sheetLettered, 44, "Restart the kata daemon"}}, handle: openEmbeddingsCard, when: selectedConfigOffers(ConfigRestart)},
	{action: ConfirmSwitchDocbankAction, modes: []Mode{ModeSwitchDocbank}, keys: keys("y", "y"), help: "switch", footer: []Mode{ModeSwitchDocbank}, handle: confirmSwitchDocbank},
	{action: KeepDocbankAction, modes: []Mode{ModeSwitchDocbank}, keys: keys("n", "n", "escape", "esc"), help: "keep", footer: []Mode{ModeSwitchDocbank}, handle: pure(func(m Model) Model { m.ConfigPage.AskSwitch = false; return m })},
	{action: QuitNowAction, modes: []Mode{ModeSwitchDocbank}, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", handle: pure(quitNow)},
	letteredBackRow(ModeConfig, letteredBack),
}

// selectedConfigSetsUp is the condition of s: the selected row offers the Docbank switch or turning search by meaning on.
func selectedConfigSetsUp(m Model) bool {
	return selectedConfigOffers(ConfigSwitchDocbank)(m) || selectedConfigOffers(ConfigTurnOn)(m)
}

func configSetUpLabel(m Model) string {
	if f := m.SelectedConfigFile(); f != nil {
		if f.Has(ConfigTurnOn) {
			return ConfigActionLabel(*f, ConfigTurnOn)
		}
		return ConfigActionLabel(*f, ConfigSwitchDocbank)
	}
	return "Set up"
}

// configSetUp is s: what the selected row sets up asks its question first.
func configSetUp(m Model) (Model, []Cmd) {
	if f := m.SelectedConfigFile(); f != nil && f.Has(ConfigTurnOn) {
		return turnOnEmbeddings(m)
	}
	return askSwitchDocbank(m)
}

// askSwitchDocbank is s on the Docbank row in its old pinned form. It is ignored while a switch is out.
func askSwitchDocbank(m Model) (Model, []Cmd) {
	f := m.SelectedConfigFile()
	if f == nil || !f.Has(ConfigSwitchDocbank) || m.ConfigPage.Switching {
		return m, nil
	}
	m.ConfigPage.AskSwitch, m.HelpOpen = true, false
	return m, nil
}

// confirmSwitchDocbank is y: the question is dismissed and the switch goes out; its answer follows as DocbankSwitched.
func confirmSwitchDocbank(m Model) (Model, []Cmd) {
	c := &m.ConfigPage
	c.AskSwitch = false
	if c.Switching {
		return m, nil
	}
	c.Switching, c.Message, c.MessageErr = true, Progress("Switching", "Docbank"), false
	return m, []Cmd{SwitchDocbank{}}
}

// DocbankSwitchQuitRefusal is why the Pane does not quit while the Docbank switch is out: quitting would leave config.toml
// without its [docbank] section when kata then fails, as the restore runs after kata's answer.
const DocbankSwitchQuitRefusal = "Cannot quit: the Docbank switch is still running."

// refuseQuitDuringSwitch keeps the Pane open and says why, in a Notice and on the Config Page's message line when it is shown.
func refuseQuitDuringSwitch(m Model) Model {
	m.AskQuit = false
	m = m.fail(DocbankSwitchQuitRefusal)
	if m.OnConfig() {
		m.ConfigPage.Message, m.ConfigPage.MessageErr = DocbankSwitchQuitRefusal, true
	}
	return m
}

// docbankSwitched shows what the switch did. Switching outlives leaving the Page, so the answer is always reported: on the Page's
// message line, or as a Notice when the Page is not shown. A switch reads the rows again; a failed one keeps them, as kata's own
// error is all there is to show.
func docbankSwitched(m Model, msg DocbankSwitched) (Model, []Cmd) {
	c := &m.ConfigPage
	if !c.Switching {
		return m, nil
	}
	c.Switching = false
	var cmds []Cmd
	text, failed := "Switched to kata's local Docbank and restarted its daemon. docbank.key (in KATA_HOME) and docbank.manual (in tern-kata's config folder) are no longer used and can be deleted.", false
	if msg.Err != nil {
		text, failed = Cannot("switch", "Docbank", msg.Err), true
	}
	if msg.Err == nil {
		// The switch restarted the daemon: a restart the status owed is gone, and the old probe line describes the old setup.
		// kata's local Docbank, which the switch sets up, is one its probe answers 404 for, so there is nothing to ask again; a
		// probe still out is dropped so it cannot draw the old setup's line.
		c.probe, c.probes = "", c.probes.Discarded()
		cmds = append(cmds, askEmbeddings(&m, 0))
		c.relist(m.Embeddings)
	}
	if !m.OnConfig() {
		if failed {
			return m.fail(text), cmds
		}
		return m.say(text), cmds
	}
	c.Message, c.MessageErr = text, failed
	if failed {
		return m, cmds
	}
	return m, append(cmds, LoadConfigFiles{Request: c.reads.Ask()})
}

func configEditLabel(m Model) string {
	if f := m.SelectedConfigFile(); f != nil {
		return ConfigActionLabel(*f, ConfigEdit)
	}
	return "Edit"
}

// askDocbankProbe asks for the Docbank probe. The ask supersedes any read out. enterConfig builds a fresh state, so the row has no
// probe words until this ask's answer comes.
func askDocbankProbe(m *Model) Cmd {
	return LoadDocbankProbe{Request: m.ConfigPage.probes.Ask()}
}
