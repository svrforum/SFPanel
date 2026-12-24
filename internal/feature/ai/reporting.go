package ai

// How a tool tells the panel what its session is doing. deriveState reads it.

// recordBells has tmux write down when a pane rings the bell. window_bell_flag,
// the only sign there was, is not raised while anybody is attached. The time is
// the window's activity: the output that carries the bell has just moved it.
// The hook holds for the account's whole server, Claude Code's sessions
// included, and Claude rings a bell of its own: so it writes a mark of its own,
// which deriveState reads only where the tool says nothing.
var recordBells = []string{"set-hook", "-g", "alert-bell", "set-option -pF " + MarkBell + " '#{window_activity}'"}
