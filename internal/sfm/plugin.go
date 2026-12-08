package sfm

import (
	"fmt"
	"io"
	"strings"
)

// Plugin extends SFM with additional commands. Plugins are opt-in: a plugin's
// commands are reachable only when Enabled reports true for the active
// configuration. The core SFM package never imports a plugin; plugin packages
// register themselves through RegisterPlugin and are wired in by main.
type Plugin interface {
	// Name identifies the plugin in error messages and activation hints.
	Name() string
	// Enabled reports whether the plugin is active for this configuration.
	Enabled(c *Config) bool
	// Commands returns the subcommands the plugin provides.
	Commands() []Command
}

// Command is a single subcommand supplied by a plugin. MinArgs and MaxArgs
// bound the accepted positional arguments; MaxArgs of -1 means unbounded.
type Command struct {
	Name    string
	MinArgs int
	MaxArgs int
	Run     func(PluginContext) (int, error)
}

// PluginContext carries the inputs a plugin command needs.
type PluginContext struct {
	Config *Config
	Out    io.Writer
	Args   []string
}

var plugins []Plugin

// RegisterPlugin adds a plugin to the registry. It is typically called from a
// plugin package's init function.
func RegisterPlugin(p Plugin) {
	plugins = append(plugins, p)
}

// findPluginCommand returns the plugin and command that provide cmd.
func findPluginCommand(cmd string) (Plugin, Command, bool) {
	for _, p := range plugins {
		for _, pc := range p.Commands() {
			if pc.Name == cmd {
				return p, pc, true
			}
		}
	}
	return nil, Command{}, false
}

// runPluginCommand dispatches a plugin-provided subcommand. It loads the
// configuration to evaluate activation and to support path mapping. An unknown
// command is reported so the caller can fall back to its own error handling.
func runPluginCommand(cmd string, args []string, configPath string, out io.Writer) (int, error) {
	p, pc, found := findPluginCommand(cmd)
	if !found {
		return 2, fmt.Errorf("unknown command: %s", cmd)
	}
	file, e := resolveConfigFile(configPath)
	if e != nil {
		return 2, e
	}
	c, e := readConfig(file)
	if e != nil {
		return 2, e
	}
	if !p.Enabled(c) {
		return 2, fmt.Errorf("command %q requires the %q plugin; enable it with [plugins] %s = true in the config or set SFM_PLUGIN_%s=1",
			cmd, p.Name(), p.Name(), strings.ToUpper(p.Name()))
	}
	if len(args) < pc.MinArgs || pc.MaxArgs >= 0 && len(args) > pc.MaxArgs {
		return 2, fmt.Errorf("invalid arguments for %s", cmd)
	}
	return pc.Run(PluginContext{Config: c, Out: out, Args: args})
}
