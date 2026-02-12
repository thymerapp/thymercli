package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// bannerMu is held during the logo animation to prevent log output from corrupting it.
// logWriter wraps the real log output and acquires this lock before writing.
var bannerMu sync.Mutex

var (
	// Colors matching Thymer's brand (cyan/green checkmark)
	colorCyan  = lipgloss.Color("#5de4c7")
	colorDim   = lipgloss.Color("#6e7681")
	colorWhite = lipgloss.Color("#e6edf3")

	styleBanner  = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	styleVersion = lipgloss.NewStyle().Foreground(colorDim)
	styleLabel   = lipgloss.NewStyle().Foreground(colorDim)
	styleValue   = lipgloss.NewStyle().Foreground(colorWhite)
	styleSuccess = lipgloss.NewStyle().Foreground(lipgloss.Color("#3fb950"))
	styleError   = lipgloss.NewStyle().Foreground(lipgloss.Color("#f85149"))
	styleWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("#d29922"))
)

// Logo animation constants
const (
	logoCols      = 38
	logoRows      = 14
	logoNumFrames = 24
	logoFrameMs   = 46
	logoLineHW    = 1.55 // half-width of lines in visual coords
)

// isTerminal returns true if stdout is an interactive terminal
func isTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// smoothstep easing: smooth acceleration and deceleration
func smoothstep(t float64) float64 {
	t = math.Max(0, math.Min(1, t))
	return t * t * (3 - 2*t)
}

// pointNearSegment checks if point (px,py) is within distance hw of segment (ax,ay)-(bx,by)
func pointNearSegment(px, py, ax, ay, bx, by, hw float64) bool {
	dx := bx - ax
	dy := by - ay
	lenSq := dx*dx + dy*dy
	if lenSq < 0.0001 {
		d := (px-ax)*(px-ax) + (py-ay)*(py-ay)
		return d < hw*hw
	}
	// Project point onto line, clamped to segment
	t := ((px-ax)*dx + (py-ay)*dy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx := ax + t*dx
	cy := ay + t*dy
	dist := (px-cx)*(px-cx) + (py-cy)*(py-cy)
	return dist < hw*hw
}

// renderLogoFrame renders a single animation frame at time t (0.0 to 1.0)
func renderLogoFrame(t float64) string {
	// Eased rotation: 0 → 130 degrees
	// Use ease-out (fast start, slow end) to match the CSS animation timing
	rotT := 1.0 - math.Pow(1.0-t, 2.2)
	angle := rotT * 130.0 * math.Pi / 180.0

	// Arm lengths evolve over time
	// Stem (originally pointing down): slight extension
	stemLen := 10.0 + t*1.5

	// Right arm of the T crossbar: minor growth
	rightLen := 4.5 + t*1.0

	// Left arm: extends significantly in the second half (the key morphing moment)
	leftT := math.Max(0, (t-0.4)/0.6)
	leftT = smoothstep(leftT)
	leftLen := 4.5 + leftT*8.5

	cosA := math.Cos(angle)
	sinA := math.Sin(angle)

	// Directions after clockwise rotation (screen coords, y-down):
	// Stem was (0, 1) [down]:    → (-sinA, cosA)
	// Right was (1, 0) [right]:  → (cosA, sinA)
	// Left was (-1, 0) [left]:   → (-cosA, -sinA)
	stemEx := -sinA * stemLen
	stemEy := cosA * stemLen
	rightEx := cosA * rightLen
	rightEy := sinA * rightLen
	leftEx := -cosA * leftLen
	leftEy := -sinA * leftLen

	// Compute bounding box of all endpoints to auto-center in grid
	padding := logoLineHW + 0.5
	points := [][2]float64{{0, 0}, {stemEx, stemEy}, {rightEx, rightEy}, {leftEx, leftEy}}
	minX, maxX := 0.0, 0.0
	minY, maxY := 0.0, 0.0
	for _, p := range points {
		if p[0]-padding < minX {
			minX = p[0] - padding
		}
		if p[0]+padding > maxX {
			maxX = p[0] + padding
		}
		if p[1]-padding < minY {
			minY = p[1] - padding
		}
		if p[1]+padding > maxY {
			maxY = p[1] + padding
		}
	}

	// Junction position: center the shape within the grid
	// Grid visual coords: x in [0, logoCols], y in [0, logoRows*2]
	gridW := float64(logoCols)
	gridH := float64(logoRows) * 2.0
	jx := (gridW - (maxX + minX)) / 2.0
	jy := (gridH - (maxY + minY)) / 2.0

	// Rasterize onto the character grid
	var sb strings.Builder
	for r := 0; r < logoRows; r++ {
		for c := 0; c < logoCols; c++ {
			// Cell center in visual coords
			// x = column (1 unit per col), y = row * 2 (chars are ~2x taller than wide)
			px := float64(c) + 0.5
			py := float64(r)*2.0 + 1.0

			if pointNearSegment(px, py, jx, jy, jx+stemEx, jy+stemEy, logoLineHW) ||
				pointNearSegment(px, py, jx, jy, jx+rightEx, jy+rightEy, logoLineHW) ||
				pointNearSegment(px, py, jx, jy, jx+leftEx, jy+leftEy, logoLineHW) {
				sb.WriteRune('█')
			} else {
				sb.WriteRune(' ')
			}
		}
		if r < logoRows-1 {
			sb.WriteRune('\n')
		}
	}

	return sb.String()
}

// animateLogo plays the T→checkmark animation in the terminal
func animateLogo() {
	if !isTerminal() || quietOutput {
		return
	}

	// Pre-generate all frames
	frames := make([]string, logoNumFrames)
	for i := 0; i < logoNumFrames; i++ {
		t := float64(i) / float64(logoNumFrames-1)
		frames[i] = renderLogoFrame(t)
	}

	// Hide cursor during animation
	fmt.Print("\033[?25l")

	for i, frame := range frames {
		if i > 0 {
			// Move cursor up to overwrite previous frame
			fmt.Printf("\033[%dA", logoRows)
		}

		lines := strings.Split(frame, "\n")
		for _, line := range lines {
			// Render in cyan, with 2-space indent
			fmt.Print("\r" + styleBanner.Render("  "+line) + "\033[K\n")
		}

		if i == 0 {
			// Brief pause on the T before it starts moving
			time.Sleep(250 * time.Millisecond)
		} else if i < len(frames)-1 {
			time.Sleep(logoFrameMs * time.Millisecond)
		}
	}

	// Show cursor again
	fmt.Print("\033[?25h")
}

// printStaticLogo prints the final logo frame without animation
func printStaticLogo() {
	frame := renderLogoFrame(1.0)
	lines := strings.Split(frame, "\n")
	for _, line := range lines {
		fmt.Println(styleBanner.Render("  " + line))
	}
}

func printBanner() {
	if quietOutput {
		return
	}
	bannerMu.Lock()
	fmt.Println()
	if isTerminal() {
		animateLogo()
	} else {
		printStaticLogo()
	}
	fmt.Println(styleVersion.Render("  v" + fullVersion()))
	fmt.Println()
	bannerMu.Unlock()
}

// bannerAwareWriter wraps an io.Writer and holds bannerMu during writes,
// preventing log output from interleaving with the logo animation.
type bannerAwareWriter struct {
	inner io.Writer
}

func (w *bannerAwareWriter) Write(p []byte) (n int, err error) {
	bannerMu.Lock()
	defer bannerMu.Unlock()
	return w.inner.Write(p)
}

