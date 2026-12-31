// byte: a menu of commands defined in commands.json.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

type Question struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Action struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Confirm     bool       `json:"confirm"`
	Questions   []Question `json:"questions"`
	Dir         string     `json:"dir"` // optional, relative to the global one
	Steps       [][]string `json:"steps"`
	OnError     string     `json:"onError"`
	Message     string     `json:"message"` // shown when everything goes well
	Defer       bool       `json:"defer"`   // runs the steps on exit, once a day
}

type Config struct {
	Texts   map[string]string `json:"texts"` // override the defaults below
	Title   string            `json:"title"`
	Dir     string            `json:"dir"`
	Actions []Action          `json:"actions"`
}

// Default texts, each one can be overridden in "texts" in the JSON file.
// Words in {braces} are filled in by byte.
var texts = map[string]string{
	// menu and messages
	"exit":        "Exit – always close byte with this entry",
	"yes":         "Yes",
	"no":          "No",
	"confirm":     `Run "{action}"?`,
	"empty":       "type something",
	"deferred":    "Noted: it will be sent when you close byte with Exit (at most once a day).",
	"alreadySent": "{action}: already sent today. Still pending: it will go when you close byte another day.",
	"sending":     "Sending: {action}",
	"done":        "✓ Done",
	"interrupted": "Interrupted",
	"error":       "✗ Error: {error}",
	"pressEnter":  "Press Enter to close",
	"timeFormat":  "2006-01-02 15:04", // Go layout, used for {{time}}
	// configuration errors
	"noActions":      "no actions defined",
	"unknownText":    `unknown text: "{key}"`,
	"nameAndSteps":   `action "{action}": "name" and "steps" are required`,
	"deferQuestions": `action "{action}": "defer" cannot have questions`,
	"emptyStep":      `action "{action}": there is an empty step`,
	"noQuestion":     `action "{action}": {placeholder} has no question`,
}

// text returns a text with its {braces} replaced; pairs are name, value.
func text(key string, pairs ...string) string {
	for i := 0; i+1 < len(pairs); i += 2 {
		pairs[i] = "{" + pairs[i] + "}"
	}
	return strings.NewReplacer(pairs...).Replace(texts[key])
}

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

func load(file string) (Config, error) {
	var c Config
	data, err := os.ReadFile(file)
	if err != nil {
		return c, err
	}

	// Read "texts" first, so that the errors below are already translated.
	var early struct {
		Texts map[string]string `json:"texts"`
	}
	if json.Unmarshal(data, &early) == nil {
		for key, value := range early.Texts {
			if _, ok := texts[key]; ok {
				texts[key] = value
			}
		}
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // so a typo in a key does not pass silently
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	for key := range c.Texts {
		if _, ok := texts[key]; !ok {
			return c, errors.New(text("unknownText", "key", key))
		}
	}
	if len(c.Actions) == 0 {
		return c, errors.New(text("noActions"))
	}
	for _, a := range c.Actions {
		if a.Name == "" || len(a.Steps) == 0 {
			return c, errors.New(text("nameAndSteps", "action", a.Name))
		}
		known := map[string]bool{"time": true} // {{time}} is automatic
		if a.Defer && len(a.Questions) > 0 {
			return c, errors.New(text("deferQuestions", "action", a.Name))
		}
		for _, q := range a.Questions {
			known[q.ID] = true
		}
		for _, step := range a.Steps {
			if len(step) == 0 {
				return c, errors.New(text("emptyStep", "action", a.Name))
			}
			for _, m := range placeholder.FindAllStringSubmatch(strings.Join(step, " "), -1) {
				if !known[m[1]] {
					return c, errors.New(text("noQuestion", "action", a.Name, "placeholder", m[0]))
				}
			}
		}
	}
	// "dir" is relative to the location of the JSON file
	if !filepath.IsAbs(c.Dir) {
		c.Dir = filepath.Join(filepath.Dir(file), c.Dir)
	}
	return c, nil
}

func now() []string {
	return []string{"{{time}}", time.Now().Format(texts["timeFormat"])}
}

// theme leaves text in the terminal's own colors, so that it stays readable
// on both light and dark backgrounds.
func theme() *huh.Theme {
	t := huh.ThemeBase()
	button := lipgloss.NewStyle().Padding(0, 2).MarginRight(1)
	t.Focused.FocusedButton = button.Reverse(true)
	t.Focused.BlurredButton = button
	return t
}

func run(a Action, dir string) error {
	values := now()
	for _, q := range a.Questions {
		var answer string
		err := huh.NewInput().Title(q.Text).Value(&answer).
			Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New(text("empty"))
				}
				return nil
			}).WithTheme(theme()).Run()
		if err != nil {
			return err
		}
		values = append(values, "{{"+q.ID+"}}", answer)
	}

	if a.Confirm {
		var ok bool
		err := huh.NewConfirm().Title(text("confirm", "action", a.Name)).
			Affirmative(text("yes")).Negative(text("no")).Value(&ok).WithTheme(theme()).Run()
		if err != nil || !ok {
			return err
		}
	}

	if a.Defer {
		if err := mark(a.Name, func(e *Entry) { e.Pending = true }); err != nil {
			return err
		}
		fmt.Println("\n" + text("deferred"))
		return nil
	}

	if execute(a, dir, values) {
		fmt.Println("\n" + text("done"))
		if a.Message != "" {
			fmt.Println(a.Message)
		}
	}
	return nil
}

// execute runs the steps in order and stops at the first problem.
func execute(a Action, dir string, values []string) bool {
	r := strings.NewReplacer(values...)
	for _, step := range a.Steps {
		args := make([]string, len(step))
		for i, s := range step {
			args[i] = r.Replace(s)
		}
		fmt.Printf("\n> %s\n", strings.Join(args, " "))
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if filepath.IsAbs(a.Dir) {
			cmd.Dir = a.Dir
		} else if a.Dir != "" {
			cmd.Dir = filepath.Join(dir, a.Dir)
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		// Ctrl+C stops the running command, not byte: back to the menu
		interrupted := make(chan os.Signal, 1)
		signal.Notify(interrupted, os.Interrupt)
		err := cmd.Run()
		signal.Stop(interrupted)
		if len(interrupted) > 0 {
			fmt.Println("\n" + text("interrupted"))
			return false
		}
		if err != nil {
			fmt.Printf("\n%s\n%s\n", text("error", "error", err.Error()), a.OnError)
			return false
		}
	}
	return true
}

// Entry remembers, between one launch and the next, what is left to send.
type Entry struct {
	Pending  bool   `json:"pending"`
	LastSent string `json:"lastSent"` // day of the last successful send
}

var stateFile string

func readState() (map[string]Entry, error) {
	state := map[string]Entry{}
	data, err := os.ReadFile(stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return nil, err
	}
	return state, json.Unmarshal(data, &state)
}

func mark(name string, change func(*Entry)) error {
	state, err := readState()
	if err != nil {
		return err
	}
	e := state[name]
	change(&e)
	state[name] = e
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(stateFile, data, 0o644)
}

// sendPending runs the deferred actions when byte is closed.
func sendPending(c Config) error {
	state, err := readState()
	if err != nil {
		return err
	}
	today := time.Now().Format("2006-01-02")
	for _, a := range c.Actions {
		e := state[a.Name]
		if !a.Defer || !e.Pending {
			continue
		}
		if e.LastSent == today {
			fmt.Println("\n" + text("alreadySent", "action", a.Name))
			continue
		}
		fmt.Println("\n" + text("sending", "action", a.Name))
		if !execute(a, c.Dir, now()) {
			fmt.Println(text("pressEnter"))
			fmt.Scanln()
			continue
		}
		if err := mark(a.Name, func(e *Entry) { e.Pending, e.LastSent = false, today }); err != nil {
			return err
		}
	}
	return nil
}

// findFile picks the commands file: the argument if given, otherwise
// commands.json in the current folder, otherwise next to the executable.
func findFile() (string, error) {
	if len(os.Args) > 1 {
		return filepath.Abs(os.Args[1])
	}
	_, err := os.Stat("commands.json")
	if err == nil {
		return filepath.Abs("commands.json")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Join(filepath.Dir(exe), "commands.json"), nil
}

// statePath keeps the state in the user's own config folder, so that a
// downloaded folder cannot come with actions already marked as pending.
func statePath(file string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "byte")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(file))
	return filepath.Join(dir, fmt.Sprintf("%x.json", sum[:8])), nil
}

func start() error {
	file, err := findFile()
	if err != nil {
		return err
	}
	c, err := load(file)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}

	stateFile, err = statePath(file)
	if err != nil {
		return err
	}

	for {
		var choice int
		options := make([]huh.Option[int], 0, len(c.Actions)+1)
		for i, a := range c.Actions {
			label := a.Name
			if a.Description != "" {
				label += " – " + a.Description
			}
			options = append(options, huh.NewOption(label, i))
		}
		options = append(options, huh.NewOption(text("exit"), -1))

		err := huh.NewSelect[int]().Title(c.Title).Options(options...).Value(&choice).WithTheme(theme()).Run()
		if errors.Is(err, huh.ErrUserAborted) || (err == nil && choice < 0) {
			return sendPending(c)
		}
		if err != nil {
			return err
		}
		// Ctrl+C inside an action goes back to the menu
		if err := run(c.Actions[choice], c.Dir); err != nil && !errors.Is(err, huh.ErrUserAborted) {
			return err
		}
	}
}

func main() {
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "byte:", err)
		if runtime.GOOS == "windows" { // on double click the window would close at once
			fmt.Fprintln(os.Stderr, text("pressEnter"))
			fmt.Scanln()
		}
		os.Exit(1)
	}
}
