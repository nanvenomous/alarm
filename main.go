package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

//go:embed version
var version string

var (
	titleStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F9FF")).Background(lipgloss.Color("#7C3AED")).Padding(0, 2).Bold(true)
	subtitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#94A3B8"))
	cardStyle     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#7C3AED")).Padding(1, 2).MarginBottom(1)
	labelStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#C4B5FD")).Bold(true)
	valueStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FDE68A")).Bold(true)
	helpStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#94A3B8"))
	errorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F87171")).Bold(true)
	successStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Bold(true)
	inputStyle    = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("#A855F7")).Padding(0, 1).Width(18)
)

func main() {
	use24HourFlag := flag.Bool("24hr", false, "enter alarm time using the 24-hour clock (e.g. 21:30)")
	versionFlag := flag.Bool("version", false, "get version of cli")
	flag.Parse()

	if versionFlag != nil && *versionFlag {
		fmt.Println(version)
		os.Exit(0)
	}

	use12Hour := !*use24HourFlag

	if err := alarm(use12Hour); err != nil {
		panic(err)
	}
}

func alarm(use12Hour bool) error {
	program := tea.NewProgram(initialModel(use12Hour), tea.WithAltScreen())
	_, err := program.Run()
	return err
}

type state int

const (
	stateSetTime state = iota
	stateCountdown
	stateAlarmed
)

type tickMsg time.Time
type alarmMsg struct{}

type model struct {
	state     state
	timeInput textinput.Model
	target    time.Time
	duration  time.Duration
	remaining time.Duration
	err       error
	use12Hour bool
	progress  progress.Model
	width     int
	height    int
}

func initialModel(use12Hour bool) model {
	ti := textinput.New()
	ti.Placeholder = placeholder(use12Hour)
	ti.CharLimit = charLimit(use12Hour)
	ti.Prompt = ""
	ti.Focus()
	ti.TextStyle = valueStyle
	ti.PlaceholderStyle = subtitleStyle
	ti.Cursor.Style = valueStyle
	ti.Width = 16
	ti.SetValue(defaultInput(use12Hour))

	prog := progress.New(
		progress.WithDefaultScaledGradient(),
		progress.WithWidth(40),
		progress.WithoutPercentage(),
	)

	return model{
		state:     stateSetTime,
		timeInput: ti,
		use12Hour: use12Hour,
		progress:  prog,
	}
}

func (m model) Init() tea.Cmd {
	return textinput.Blink
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if msg.Width > 0 {
			m.progress.Width = progressBarWidth(msg.Width)
		}
		return m, nil
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC || msg.String() == "q" {
			return m, tea.Quit
		}

		if m.state == stateSetTime {
			switch msg.Type {
			case tea.KeyEnter:
				target, err := parseAlarmTime(strings.TrimSpace(m.timeInput.Value()), m.use12Hour)
				if err != nil {
					m.err = err
					return m, nil
				}
				m.target = target
				m.remaining = target.Sub(time.Now())
				m.duration = m.remaining
				m.state = stateCountdown
				m.err = nil
				return m, tickCmd()
			}

			var cmd tea.Cmd
			m.timeInput, cmd = m.timeInput.Update(msg)
			return m, cmd
		}

	case tickMsg:
		if m.state != stateCountdown {
			return m, nil
		}

		now := time.Now()
		if !m.target.IsZero() {
			m.remaining = m.target.Sub(now)
		}

		if m.remaining <= 0 {
			m.state = stateAlarmed
			m.remaining = 0
			return m, triggerAlarmPopupCmd(m.target, m.use12Hour)
		}

		return m, tickCmd()

	case alarmMsg:
		return m, nil
	}

	return m, nil
}

func (m model) View() string {
	var content string
	switch m.state {
	case stateSetTime:
		content = renderSetTime(m)
	case stateCountdown:
		content = renderCountdown(m)
	case stateAlarmed:
		content = renderAlarmed(m)
	default:
		return ""
	}

	return m.center(content)
}

func renderSetTime(m model) string {
	description := subtitleStyle.Render(fmt.Sprintf(
		"Enter alarm time using the %s clock. Examples: %s",
		clockLabel(m.use12Hour),
		examples(m.use12Hour),
	))

	current := labelValue("Current", formatDisplayTime(time.Now(), m.use12Hour))
	input := inputStyle.Render(m.timeInput.View())

	body := lipgloss.JoinVertical(lipgloss.Left,
		description,
		current,
		labelStyle.Render("Target time:"),
		input,
	)

	sections := []string{
		titleStyle.Render("Alarm Clock"),
		cardStyle.Render(body),
		helpStyle.Render("Press Enter to arm • Esc/q to quit"),
	}

	if m.err != nil {
		sections = append(sections, errorStyle.Render(m.err.Error()))
	}

	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func renderCountdown(m model) string {
	target := labelValue("Target", formatDisplayTime(m.target, m.use12Hour))
	remaining := labelValue("Time left", formatDuration(m.remaining))

	percentLeft := m.timeLeftPercent()
	progressView := remainingProgressView(m.progress, percentLeft)

	body := lipgloss.JoinVertical(lipgloss.Left,
		target,
		remaining,
		subtitleStyle.Render(fmt.Sprintf("%2.0f%% left", percentLeft*100)),
		progressView,
	)

	sections := []string{
		titleStyle.Render("Alarm Armed"),
		cardStyle.Render(body),
		helpStyle.Render("Press q to cancel early."),
	}

	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func renderAlarmed(m model) string {
	info := lipgloss.JoinVertical(lipgloss.Left,
		labelValue("Scheduled for", formatDisplayTime(m.target, m.use12Hour)),
		subtitleStyle.Render("A popup/notification should also be visible."),
	)

	sections := []string{
		successStyle.Render("Alarm triggered!"),
		cardStyle.Render(info),
		helpStyle.Render("Press q to exit."),
	}

	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func (m model) timeLeftPercent() float64 {
	if m.duration <= 0 {
		return 0
	}
	percent := float64(m.remaining) / float64(m.duration)
	if percent < 0 {
		percent = 0
	}
	if percent > 1 {
		percent = 1
	}
	return percent
}

func labelValue(label, value string) string {
	return lipgloss.JoinHorizontal(lipgloss.Left,
		labelStyle.Render(label+":"),
		" ",
		valueStyle.Render(value),
	)
}

func placeholder(use12Hour bool) string {
	if use12Hour {
		return "03:30 PM"
	}
	return "07:30"
}

func charLimit(use12Hour bool) int {
	if use12Hour {
		return 11
	}
	return 8
}

func defaultInput(use12Hour bool) string {
	if use12Hour {
		return time.Now().Add(time.Minute).Format("03:04 PM")
	}
	return time.Now().Add(time.Minute).Format("15:04")
}

func examples(use12Hour bool) string {
	if use12Hour {
		return "03:30 PM or 07:15:10 AM"
	}
	return "07:30 or 21:15:10"
}

func clockLabel(use12Hour bool) string {
	if use12Hour {
		return "12-hour"
	}
	return "24-hour"
}

func formatDisplayTime(t time.Time, use12Hour bool) string {
	if use12Hour {
		return t.Format("Mon 02 Jan 2006 03:04:05 PM")
	}
	return t.Format("Mon 02 Jan 2006 15:04:05")
}

func parseAlarmTime(input string, use12Hour bool) (time.Time, error) {
	if input == "" {
		return time.Time{}, errors.New("please provide a time like 07:30")
	}

	cleaned := strings.TrimSpace(input)
	var layouts []string
	if use12Hour {
		cleaned = strings.ToUpper(cleaned)
		layouts = []string{
			"3:04:05 PM", "03:04:05 PM", "3:04:05PM", "03:04:05PM",
			"3:04 PM", "03:04 PM", "3:04PM", "03:04PM",
		}
	} else {
		layouts = []string{"15:04:05", "15:04"}
	}

	now := time.Now()
	var parsed time.Time
	var err error
	for _, layout := range layouts {
		parsed, err = time.ParseInLocation(layout, cleaned, now.Location())
		if err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("unable to parse time %q", input)
	}

	target := time.Date(
		now.Year(),
		now.Month(),
		now.Day(),
		parsed.Hour(),
		parsed.Minute(),
		parsed.Second(),
		0,
		now.Location(),
	)

	if !target.After(now) {
		target = target.Add(24 * time.Hour)
	}

	return target, nil
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%02dh %02dm %02ds", h, m, s)
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func triggerAlarmPopupCmd(target time.Time, use12Hour bool) tea.Cmd {
	return func() tea.Msg {
		message := fmt.Sprintf("Alarm for %s is ringing!", formatClockTime(target, use12Hour))

		cmd := exec.Command("zenity", "--info", "--title", "Alarm", "--text", message)
		if err := cmd.Run(); err != nil {
			_ = exec.Command("notify-send", "Alarm", message).Run()
		}

		return alarmMsg{}
	}
}

func formatClockTime(t time.Time, use12Hour bool) string {
	if use12Hour {
		return t.Format("03:04:05 PM")
	}
	return t.Format("15:04:05")
}

func remainingProgressView(prog progress.Model, percent float64) string {
	percent = math.Max(0, math.Min(1, percent))

	switch {
	case prog.Width <= 0:
		return prog.ViewAs(percent)
	case percent <= 0:
		return prog.ViewAs(0)
	case percent >= 1:
		return prog.ViewAs(1)
	}

	totalWidth := prog.Width
	fillWidth := int(math.Round(percent * float64(totalWidth)))

	if fillWidth <= 0 {
		return prog.ViewAs(0)
	}
	if fillWidth >= totalWidth {
		return prog.ViewAs(1)
	}

	emptyWidth := totalWidth - fillWidth
	emptyBar := prog.ViewAs(0)
	fillBar := prog.ViewAs(1)

	leftEmpty := ansi.Truncate(emptyBar, emptyWidth, "")
	rightFill := ansi.TruncateLeft(fillBar, emptyWidth, "")

	return leftEmpty + rightFill
}

func (m model) center(content string) string {
	if content == "" {
		return content
	}

	if m.width <= 0 && m.height <= 0 {
		return content
	}

	width := m.width
	height := m.height

	if width <= 0 {
		width = lipgloss.Width(content)
	}
	if height <= 0 {
		height = lipgloss.Height(content)
	}

	return lipgloss.Place(
		width,
		height,
		lipgloss.Center,
		lipgloss.Center,
		content,
		lipgloss.WithWhitespaceChars(" "),
	)
}

func progressBarWidth(totalWidth int) int {
	const (
		minWidth = 10
		maxWidth = 60
		padding  = 12
	)

	width := totalWidth - padding
	if width < minWidth {
		width = minWidth
	}
	if width > maxWidth {
		width = maxWidth
	}
	return width
}
