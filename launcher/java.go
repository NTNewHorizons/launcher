package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	newestModern = "25"
	minModern    = 17 // what LWJGL3ify needs
)

const (
	netArgs = "-Dfml.readTimeout=180 -Dfml.loginTimeout=180"
	g1Args  = "-XX:+UnlockExperimentalVMOptions -XX:MaxGCPauseMillis=100 -XX:G1NewSizePercent=30 -XX:G1MaxNewSizePercent=50 -XX:G1HeapRegionSize=16M"
)

// modernVersion is the Java the launcher downloads for LWJGL3ify.
func (a *App) modernVersion() string {
	if v := a.st.Settings.ModernJava; v != "8" && javaBuilds[v].url != "" {
		return v
	}
	return newestModern
}

// oldJava runs the game without LWJGL3ify. With it, this one only starts the modern Java.
func (a *App) oldJava() string {
	if p := a.st.Settings.JavaPath; p != "" {
		return p
	}
	return a.javaExe("8")
}

func (a *App) modernExe() string {
	if p := a.st.Settings.ModernPath; p != "" {
		return p
	}
	return a.javaExe(a.modernVersion())
}

func (a *App) modernMajor() int {
	if p := a.st.Settings.ModernPath; p != "" {
		_, n, err := findJava(p)
		if err != nil {
			n = minModern
		}
		majors.Store(p, n)
		return n
	}
	n, _ := strconv.Atoi(a.modernVersion())
	return n
}

var majors sync.Map // path -> version, because the page asks all the time and finding out starts that Java

// ownArgs are the launcher's own arguments, without the player's. The caller holds mu.
func (a *App) ownArgs() []string {
	s := a.st.Settings
	extra := splitArgs(s.ExtraJavaArgs)
	var l []string
	if s.Modern != nil && !*s.Modern {
		l = oldArgs(extra)
	} else if n, ok := majors.Load(s.ModernPath); ok {
		l = modernArgs(n.(int), extra)
	} else {
		l = modernArgs(a.modernMajor(), extra)
	}
	return l[:len(l)-len(extra)]
}

// checkPicked looks at the player's own Javas again, because updating a JDK often moves it to another folder.
func (a *App) checkPicked() error {
	s := a.st.Settings
	if s.JavaPath != "" {
		if _, err := pickJava(s.JavaPath, false); err != nil {
			return fmt.Errorf("Your own Java 8 cannot be used. %w You can change it in Settings.", err)
		}
	}
	if s.ModernPath != "" && a.wantModern() {
		if _, err := pickJava(s.ModernPath, true); err != nil {
			return fmt.Errorf("Your own Java for LWJGL3ify cannot be used. %w You can change it in Settings.", err)
		}
	}
	return nil
}

func (a *App) ensureOldJava(ctx context.Context, t *Task) error {
	if a.st.Settings.JavaPath != "" {
		return nil
	}
	return a.ensureJava(ctx, t, "8")
}

func (a *App) ensureModernJava(ctx context.Context, t *Task) error {
	if a.st.Settings.ModernPath != "" {
		return nil
	}
	return a.ensureJava(ctx, t, a.modernVersion())
}

// pickJava finds the program for a path the player gave, and tells whether NTNH can use it.
func pickJava(p string, modern bool) (string, error) {
	exe, n, err := findJava(p)
	switch {
	case err != nil:
		return "", err
	case modern && n < minModern:
		return "", fmt.Errorf("LWJGL3ify needs Java %d or newer, and that is Java %d.", minModern, n)
	case !modern && n != 8:
		return "", fmt.Errorf("This has to be Java 8, and that is Java %d.", n)
	}
	return exe, nil
}

// findJava takes the program itself or the folder it is installed in.
func findJava(p string) (exe string, major int, err error) {
	p = strings.Trim(strings.TrimSpace(p), `"`)
	if !filepath.IsAbs(p) {
		return "", 0, errors.New("Give the full path to a Java.")
	}
	p = filepath.Clean(p)
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(p)), ".exe")
	tries := []string{filepath.Join(p, "bin", javaFile), filepath.Join(p, javaFile), filepath.Join(p, "Contents", "Home", "bin", javaFile)}
	if base == "java" || base == "javaw" { // javaw does not open a console window
		tries = append(tries, filepath.Join(filepath.Dir(p), javaFile), p)
	}
	for _, x := range tries {
		if st, e := os.Stat(x); e == nil && !st.IsDir() {
			exe = x
			break
		}
	}
	if exe == "" {
		return "", 0, fmt.Errorf("There is no Java at %s.", p)
	}
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	out, err := exec.CommandContext(ctx, exe, "-version").CombinedOutput()
	if err != nil {
		logf("java at %s: %v %s", exe, err, out)
		return "", 0, fmt.Errorf("The Java at %s does not start.", p)
	}
	major, err = readVersion(string(out))
	return exe, major, err
}

var versionRe = regexp.MustCompile(`version "(?:1\.)?(\d+)`)

func readVersion(out string) (int, error) {
	m := versionRe.FindStringSubmatch(out)
	if m == nil {
		return 0, errors.New("That program does not say which Java it is.")
	}
	if !strings.Contains(out, "64-Bit") && !strings.Contains(out, "64-bit") {
		return 0, errors.New("That is a 32-bit Java, which cannot use enough memory for NTNH.")
	}
	return strconv.Atoi(m[1])
}

var gcRe = regexp.MustCompile(`^-XX:\+Use\w+GC$`)

// ownGC tells whether the player picked a garbage collector. Java does not start with two of them.
func ownGC(extra []string) bool {
	for _, x := range extra {
		if gcRe.MatchString(x) {
			return true
		}
	}
	return false
}

func oldArgs(extra []string) []string {
	var l []string
	if !ownGC(extra) {
		l = append(l, "-XX:+UseG1GC")
	}
	return append(append(append(l, strings.Fields(g1Args)...), strings.Fields(netArgs)...), extra...)
}

// modernArgs only uses options that this version knows, because Java does not start with any other.
func modernArgs(major int, extra []string) []string {
	var l []string
	if !ownGC(extra) {
		l = append(l, "-XX:+UseZGC")
		if major >= 21 && major < 23 { // later it always is
			l = append(l, "-XX:+ZGenerational")
		}
	}
	if major >= 25 {
		l = append(l, "-XX:+UseCompactObjectHeaders")
	}
	return append(append(l, strings.Fields(netArgs)...), extra...)
}

// starterArgs are for the Java 8 that starts the modern one. It hands on the properties, and may not know the rest.
func starterArgs(extra []string) []string {
	l := strings.Fields(netArgs)
	for _, x := range extra {
		if strings.HasPrefix(x, "-D") {
			l = append(l, x)
		}
	}
	return l
}

// splitArgs follows the engine's rules: a backslash only means something inside quotes, before a quote or another one.
func splitArgs(s string) (l []string) {
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			l = append(l, cur.String())
			cur.Reset()
		}
	}
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case quote != 0 && c == '\\' && i+1 < len(r) && (r[i+1] == quote || r[i+1] == '\\'):
			i++
			cur.WriteRune(r[i])
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(c)
		case c == ' ' || c == '\t':
			flush()
		case c == '"' || c == '\'':
			quote = c
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return
}

func joinArgs(l []string) string {
	q := make([]string, len(l))
	for i, x := range l {
		if q[i] = x; strings.ContainsAny(x, " \t\"'") {
			q[i] = iniQuote(x)
		}
	}
	return strings.Join(q, " ")
}
