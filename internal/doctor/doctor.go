// Package doctor answers the question every agent gets wrong on Windows:
// "which shell should I use for this command?"
package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Shell is a command interpreter, with the capabilities the contract depends on.
type Shell struct {
	ID        string `json:"id"` // cmd | powershell | pwsh | gitbash | wsl
	Path      string `json:"path,omitempty"`
	POSIX     bool   `json:"posix"`    // bash-compatible syntax
	ChainOps  bool   `json:"chainOps"` // parses && and ||
	SafeArgv  bool   `json:"safeArgv"` // native argv passing preserves embedded quotes
	Available bool   `json:"available"`
	Notes     string `json:"notes,omitempty"`
}

// Environment is the probe result.
type Environment struct {
	GOOS        string   `json:"goos"`
	IsWindows   bool     `json:"isWindows"`
	Shells      []Shell  `json:"shells"`
	Recommended string   `json:"recommended"`
	Reason      string   `json:"reason"`
	Risky       []string `json:"risky,omitempty"` // host conditions that break commands for non-syntax reasons
}

// capabilities is the static half of the model: what each interpreter guarantees.
// The tests assert on this table, and rules/antipatterns.json must stay consistent with it.
var capabilities = map[string]Shell{
	"cmd": {
		ID: "cmd", POSIX: false, ChainOps: true, SafeArgv: false,
		Notes: "Escape char ^, no command substitution, %VAR% expands even inside quotes, and the /c outer-quote stripping rule make this the worst default for agents. Built-ins only.",
	},
	"powershell": {
		ID: "powershell", POSIX: false, ChainOps: false, SafeArgv: false,
		Notes: "Windows PowerShell 5.1: no && or ||, legacy $PSNativeCommandArgumentPassing drops embedded quotes, curl/wget are aliases, > writes UTF-16LE. Fallback only.",
	},
	"pwsh": {
		ID: "pwsh", POSIX: false, ChainOps: true, SafeArgv: true,
		Notes: "PowerShell 7.3+: && works, $PSNativeCommandArgumentPassing='Windows' preserves quotes, UTF-8 defaults. Preferred interpreter when shell features are required.",
	},
	"gitbash": {
		ID: "gitbash", POSIX: true, ChainOps: true, SafeArgv: true,
		Notes: "POSIX syntax next to Windows binaries: MSYS rewrites /switches and C:\\ paths (set MSYS_NO_PATHCONV=1, MSYS2_ARG_CONV_EXCL='*'). Also the shell several agent CLIs require on Windows.",
	},
	"wsl": {
		ID: "wsl", POSIX: true, ChainOps: true, SafeArgv: true,
		Notes: "Correct bash semantics, but Windows files are only under /mnt/c: slow I/O, different paths, no Windows binaries in PATH. Choose deliberately, never by accident.",
	},
}

// order is the discovery order used for reporting.
var order = []string{"cmd", "powershell", "pwsh", "gitbash", "wsl"}

func systemRoot() string {
	for _, k := range []string{"SystemRoot", "WINDIR", "SYSTEMROOT"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return `C:\Windows`
}

// Probe locates the interpreters on this host. On non-Windows systems the paths simply do
// not resolve, so the capability model and recommendation logic stay testable anywhere.
func Probe() *Environment {
	root := systemRoot()
	paths := map[string][]string{
		"cmd":        {filepath.Join(root, "System32", "cmd.exe")},
		"powershell": {filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")},
		"pwsh":       {filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"), `C:\Program Files\PowerShell\7\pwsh.exe`},
		"gitbash": {
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
			`C:\Program Files\Git\bin\bash.exe`,
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
		},
		"wsl": {filepath.Join(root, "System32", "wsl.exe")},
	}

	env := &Environment{GOOS: runtime.GOOS, IsWindows: runtime.GOOS == "windows"}
	for _, id := range order {
		s := capabilities[id]
		for _, p := range paths[id] {
			if exists(p) {
				s.Path = p
				s.Available = true
				break
			}
		}
		if !s.Available {
			// Fall back to PATH lookup for interpreters installed outside their defaults.
			if p := findInPath(s.ID + ".exe"); p != "" {
				s.Path, s.Available = p, true
			} else if id == "gitbash" {
				if p := findInPath("bash.exe"); p != "" {
					s.Path, s.Available = p, true
				}
			}
		}
		env.Shells = append(env.Shells, s)
	}
	env.Recommended, env.Reason = recommend(env.Shells)
	env.Risky = riskFlags(env)
	return env
}

// recommend ranks available shells: pwsh > gitbash > powershell > cmd > direct.
func recommend(shells []Shell) (string, string) {
	avail := map[string]Shell{}
	for _, s := range shells {
		if s.Available {
			avail[s.ID] = s
		}
	}
	if s, ok := avail["pwsh"]; ok {
		return s.ID, "PowerShell 7 is installed: && parses, $PSNativeCommandArgumentPassing preserves embedded quotes, UTF-8 is the default."
	}
	if s, ok := avail["gitbash"]; ok {
		return s.ID, "pwsh not found; Git Bash gives the POSIX semantics the model already knows, with documented path-conversion caveats."
	}
	if s, ok := avail["powershell"]; ok {
		return s.ID, "only Windows PowerShell 5.1 is available: never emit &&, never rely on embedded quotes surviving."
	}
	if s, ok := avail["cmd"]; ok {
		return s.ID, "fallback only: use it for a single built-in, not for compound commands."
	}
	return "direct", "no usable shell detected; launch executables with an argv vector"
}

func riskFlags(env *Environment) []string {
	var risky []string
	if cp := os.Getenv("COMSPEC"); cp != "" && !strings.Contains(strings.ToLower(cp), "cmd.exe") {
		risky = append(risky, "COMSPEC points somewhere unusual; harnesses that shell out via COMSPEC inherit it")
	}
	if !strings.Contains(strings.ToUpper(os.Getenv("PATHEXT")), ".CMD") {
		risky = append(risky, "PATHEXT lacks .CMD: npm/npx/yarn shims will not resolve from PATH")
	}
	if exists(filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "python.exe")) {
		risky = append(risky, "Microsoft Store python.exe alias stub is reachable: bare 'python' can exit 9009 instead of running")
	}
	if env.IsWindows && os.Getenv("USERPROFILE") == "" {
		risky = append(risky, "USERPROFILE unset: $HOME and %USERPROFILE% expansions will fail")
	}
	return risky
}

// Decision is the recommended execution form for one intended command.
type Decision struct {
	Form      string   `json:"form"` // argv | shell | scriptfile
	Shell     string   `json:"shell,omitempty"`
	Rationale string   `json:"rationale"`
	Warnings  []string `json:"warnings,omitempty"`
}

// Choose maps an intent to an execution form.
//
//	needsShell:     the task requires shell features (pipes, globs, env expansion, tests).
//	statementCount: how many commands the payload runs.
//	payload:        the script text, used to detect multi-line logic.
//
// Preference: argv > single shell statement > script file.
func Choose(needsShell bool, statementCount int, payload string) Decision {
	if !needsShell {
		return Decision{
			Form: "argv",
			Rationale: "No shell features required: pass argv straight to CreateProcess. " +
				"This is the only form where the contract can guarantee quoting.",
		}
	}
	if statementCount > 3 || strings.Contains(payload, "\n") {
		return Decision{
			Form:  "scriptfile",
			Shell: "pwsh",
			Rationale: "Long or multi-statement payloads belong in a UTF-8 .ps1 run with -File: one parse pass, " +
				"no nested quoting, and the script is reviewable before it runs.",
		}
	}
	return Decision{
		Form: "shell", Shell: "pwsh",
		Rationale: "Shell features required; pwsh 7.3+ supports && and preserves embedded quotes.",
	}
}

func exists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func findInPath(name string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		if p := filepath.Join(dir, name); exists(p) {
			return p
		}
	}
	return ""
}
