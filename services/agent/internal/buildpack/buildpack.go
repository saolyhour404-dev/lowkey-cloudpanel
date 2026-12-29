// Package buildpack detects application runtimes from repository files and
// generates multi-stage Dockerfiles (the "L0wkey buildpack") for repos that do
// not ship their own Dockerfile.
package buildpack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

// Context describes the build context.
type Context struct {
	Dir              string
	Files            []string // relative slash-separated file paths
	DockerfilePath   string
	ComposeFile      string
	RuntimeHint      string
	Version          string
	InstallCommand   string
	BuildCommand     string
	StartCommand     string
	Port             int
	PublishDirectory string
	ExtensionKeys    []string
	ExtensionDefs    map[string]protocol.ExtensionDef
}

// Detection is the outcome of source inspection.
type Detection struct {
	Runtime          string `json:"runtime"`
	Framework        string `json:"framework,omitempty"`
	BuildMethod      string `json:"build_method"` // dockerfile | compose | buildpack
	Dockerfile       string `json:"dockerfile,omitempty"`
	ComposeFile      string `json:"compose_file,omitempty"`
	PublishDirectory string `json:"publish_directory,omitempty"`
	Reason           string `json:"reason"`
}

var versionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
var packageManagerRe = regexp.MustCompile(`^(npm|pnpm|yarn|bun)@([A-Za-z0-9._-]{1,32})$`)

func (c *Context) hasFile(p string) bool {
	for _, f := range c.Files {
		if f == p {
			return true
		}
	}
	return false
}

func (c *Context) hasPrefix(prefix string) bool {
	for _, f := range c.Files {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

func (c *Context) hasSuffix(suffix string) bool {
	for _, f := range c.Files {
		if strings.HasSuffix(f, suffix) && !strings.Contains(f, "/") {
			return true
		}
	}
	return false
}

func (c *Context) hasSuffixAnywhere(suffix string) bool {
	for _, f := range c.Files {
		if strings.HasSuffix(f, suffix) {
			return true
		}
	}
	return false
}

func (c *Context) readHint(rel string, max int) string {
	if c.Dir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(c.Dir, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = b[:max]
	}
	return string(b)
}

func (c *Context) readText(max int, rels ...string) string {
	var b strings.Builder
	for _, rel := range rels {
		b.WriteString(c.readHint(rel, max))
		b.WriteByte('\n')
	}
	return b.String()
}

// Detect determines the build method and runtime.
func Detect(c *Context) Detection {
	df := c.DockerfilePath
	if df == "" {
		df = "Dockerfile"
	}
	if c.hasFile(df) {
		return Detection{Runtime: "dockerfile", BuildMethod: "dockerfile", Dockerfile: df, Reason: "found " + df + " in the source"}
	}
	if c.hasFile("Dockerfile") {
		return Detection{Runtime: "dockerfile", BuildMethod: "dockerfile", Dockerfile: "Dockerfile", Reason: "found Dockerfile in the source"}
	}
	// Explicit custom compose file first, then conventional names.
	composeCandidates := []string{}
	if cf := strings.TrimSpace(c.ComposeFile); cf != "" {
		composeCandidates = append(composeCandidates, cf)
	}
	for _, cf := range []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"} {
		if cf != strings.TrimSpace(c.ComposeFile) {
			composeCandidates = append(composeCandidates, cf)
		}
	}
	for _, cf := range composeCandidates {
		if c.hasFile(cf) {
			return Detection{Runtime: "compose", BuildMethod: "compose", ComposeFile: cf, Reason: "found " + cf}
		}
	}

	d := Detection{BuildMethod: "buildpack"}
	hint := strings.ToLower(strings.TrimSpace(c.RuntimeHint))
	if hint != "" && hint != "auto" {
		d.Runtime = hint
		d.Reason = "runtime selected manually"
		switch hint {
		case "node", "bun":
			if c.hasFile("package.json") {
				fw, _ := detectNodeFramework(c)
				d.Framework = fw
			}
		case "python":
			d.Framework = pythonFramework(c)
		case "php":
			d.Framework = phpFramework(c)
		case "java":
			d.Framework = javaFramework(c)
		case "ruby":
			if c.hasFile("config/application.rb") {
				d.Framework = "Rails"
			}
		case "dotnet":
			d.Framework = "ASP.NET Core"
		case "static":
			d.Framework = staticFramework(c)
			d.PublishDirectory = staticPublishDir(c, d.Framework)
		}
		return d
	}

	switch {
	case c.hasFile("go.mod"):
		d.Runtime, d.Reason = "go", "found go.mod"
	case c.hasFile("Cargo.toml"):
		d.Runtime, d.Reason = "rust", "found Cargo.toml"
	case c.hasFile("requirements.txt") || c.hasFile("pyproject.toml") || c.hasFile("Pipfile") || c.hasFile("manage.py"):
		d.Runtime, d.Reason = "python", "found Python project files"
		d.Framework = pythonFramework(c)
	case c.hasFile("artisan") || c.hasFile("composer.json") || c.hasFile("index.php"):
		d.Runtime, d.Reason = "php", "found composer.json / artisan / index.php"
		d.Framework = phpFramework(c)
	case c.hasFile("pom.xml") || c.hasFile("build.gradle") || c.hasFile("build.gradle.kts"):
		d.Runtime, d.Reason = "java", "found Maven/Gradle build file"
		d.Framework = javaFramework(c)
	case c.hasFile("Gemfile"):
		d.Runtime, d.Reason = "ruby", "found Gemfile"
		if c.hasFile("config/application.rb") {
			d.Framework = "Rails"
		}
	case c.hasSuffixAnywhere(".csproj") || c.hasSuffixAnywhere(".sln") || c.hasFile("Program.cs"):
		d.Runtime, d.Reason = "dotnet", "found .NET project files"
		d.Framework = "ASP.NET Core"
	case c.hasFile("package.json"):
		fw, static := detectNodeFramework(c)
		if static {
			d.Runtime, d.Framework, d.Reason = "static", fw, "found package.json for a static frontend"
			d.PublishDirectory = staticPublishDir(c, fw)
		} else if c.hasFile("bun.lockb") || c.hasFile("bun.lock") {
			d.Runtime, d.Framework, d.Reason = "bun", fw, "found bun lockfile"
		} else {
			d.Runtime, d.Framework, d.Reason = "node", fw, "found package.json"
		}
	case hasStaticEntry(c):
		d.Runtime, d.Reason = "static", "found static index.html"
		d.Framework = "Static site"
		d.PublishDirectory = staticPublishDir(c, d.Framework)
	default:
		d.Runtime = "unknown"
		d.Reason = "no supported runtime files were detected"
	}
	return d
}

func hasStaticEntry(c *Context) bool {
	for _, cand := range []string{"index.html", "public/index.html", "dist/index.html", "build/index.html", "out/index.html"} {
		if c.hasFile(cand) {
			return true
		}
	}
	return false
}

func escapeJSON(s string) string {
	// Encoder with SetEscapeHTML(false) keeps shell operators such as && and >
	// readable in generated Dockerfiles instead of emitting \u0026 / \u003e.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

func hasShellMeta(s string) bool {
	return strings.ContainsAny(s, "&|;<>()$`\\\"'*?[]{}~")
}

func cmdLine(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if hasShellMeta(cmd) {
		// Compound shell commands keep /bin/sh as the entry process (commands
		// that want to replace it use `exec` themselves). JSON exec form keeps
		// quotes, $, && and friends intact; the old shell-form `CMD "..."` handed
		// the surrounding quotes to /bin/sh, which then looked for a command
		// whose name contained the whole script and exited immediately.
		return "CMD [\"sh\", \"-c\", " + escapeJSON(cmd) + "]"
	}
	return "CMD [\"sh\", \"-c\", " + escapeJSON("exec "+cmd) + "]"
}

func versionOr(v, def string) string {
	if v == "" {
		return def
	}
	if !versionRe.MatchString(v) {
		return def
	}
	return v
}

var (
	majorMinorRe  = regexp.MustCompile(`(\d+\.\d+)`)
	dotnetTfmRe   = regexp.MustCompile(`(?i)<TargetFrameworks?>[^<]*net(\d+\.\d+)`)
	goDirectiveRe = regexp.MustCompile(`(?m)^\s*go\s+(\d+\.\d+)`)
	requiresPyRe  = regexp.MustCompile(`requires-python\s*=\s*["'][^"']*?(\d+\.\d+)`)
	pipfilePyRe   = regexp.MustCompile(`python(?:_full)?_version\s*=\s*["'](\d+\.\d+)`)
	gemfileRubyRe = regexp.MustCompile(`(?m)^\s*ruby\s+["'](\d+\.\d+)`)
	javaPomRe     = regexp.MustCompile(`<(?:java\.version|maven\.compiler\.release|maven\.compiler\.source)>(\d+)<`)
	javaGradleRe  = regexp.MustCompile(`(?:sourceCompatibility\s*=\s*|JavaLanguageVersion\.of\()['"]?(\d+)`)
	composerPhpRe = regexp.MustCompile(`(\d+\.\d+)`)
)

// firstLine returns the first non-empty line of a hint file.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

// detectNodeVersion derives the Node.js major version from project metadata
// (.nvmrc, .node-version, package.json engines) and falls back to the default.
func detectNodeVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "22")
	}
	nodeMajor := func(raw string) string {
		// Accepts plain versions ("20", "v20.11.0") and ranges (">=20.9.0", "^20").
		if m := regexp.MustCompile(`(\d{1,2})`).FindStringSubmatch(strings.TrimSpace(raw)); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= 16 && n <= 26 {
				return m[1]
			}
		}
		return ""
	}
	for _, rel := range []string{".nvmrc", ".node-version"} {
		if v := nodeMajor(firstLine(c.readHint(rel, 256))); v != "" {
			return v
		}
	}
	if pkg := readPackageJSON(c); pkg.Engines != nil {
		if v := nodeMajor(pkg.Engines["node"]); v != "" {
			return v
		}
	}
	return "22"
}

// detectPythonVersion derives the Python major.minor version from project files.
func detectPythonVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "3.12")
	}
	if m := majorMinorRe.FindStringSubmatch(firstLine(c.readHint(".python-version", 256))); len(m) == 2 {
		return m[1]
	}
	if m := requiresPyRe.FindStringSubmatch(c.readHint("pyproject.toml", 64<<10)); len(m) == 2 {
		return m[1]
	}
	if m := pipfilePyRe.FindStringSubmatch(c.readHint("Pipfile", 32<<10)); len(m) == 2 {
		return m[1]
	}
	return "3.12"
}

// detectGoVersion derives the Go major.minor version from go.mod.
func detectGoVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "1.23")
	}
	if m := goDirectiveRe.FindStringSubmatch(c.readHint("go.mod", 64<<10)); len(m) == 2 {
		return versionOr(m[1], "1.23")
	}
	return "1.23"
}

// detectDotnetVersion derives the .NET version from the first project file.
func detectDotnetVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "8.0")
	}
	for _, f := range c.Files {
		if !strings.HasSuffix(strings.ToLower(f), ".csproj") {
			continue
		}
		if m := dotnetTfmRe.FindStringSubmatch(c.readHint(f, 64<<10)); len(m) == 2 {
			return versionOr(m[1], "8.0")
		}
	}
	return "8.0"
}

// detectRubyVersion derives the Ruby major.minor version from .ruby-version/Gemfile.
func detectRubyVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "3.3")
	}
	if m := majorMinorRe.FindStringSubmatch(firstLine(c.readHint(".ruby-version", 256))); len(m) == 2 {
		return m[1]
	}
	if m := gemfileRubyRe.FindStringSubmatch(c.readHint("Gemfile", 32<<10)); len(m) == 2 {
		return m[1]
	}
	return "3.3"
}

// detectPHPVersion derives the PHP major.minor version from composer.json.
func detectPHPVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "8.4")
	}
	var meta struct {
		Require map[string]string `json:"require"`
	}
	if json.Unmarshal([]byte(c.readHint("composer.json", 256<<10)), &meta) == nil {
		if m := composerPhpRe.FindStringSubmatch(meta.Require["php"]); len(m) == 2 {
			return versionOr(m[1], "8.4")
		}
	}
	return "8.4"
}

// detectJavaVersion derives the Java feature version from Maven/Gradle build files.
func detectJavaVersion(c *Context) string {
	if v := strings.TrimSpace(c.Version); v != "" {
		return versionOr(v, "21")
	}
	for _, src := range []string{c.readHint("pom.xml", 128<<10), c.readHint("build.gradle", 64<<10), c.readHint("build.gradle.kts", 64<<10)} {
		for _, re := range []*regexp.Regexp{javaPomRe, javaGradleRe} {
			if m := re.FindStringSubmatch(src); len(m) == 2 {
				switch m[1] {
				case "17", "21":
					return m[1]
				}
			}
		}
	}
	return "21"
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// validateCommands rejects multi-line or oversized user commands so they can
// never inject extra Dockerfile instructions.
func validateCommands(c *Context) error {
	for name, v := range map[string]string{
		"install command": c.InstallCommand, "build command": c.BuildCommand, "start command": c.StartCommand,
	} {
		if len(v) > 2000 {
			return fmt.Errorf("%s is too long", name)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("%s contains invalid characters", name)
		}
	}
	return nil
}

func extBlock(c *Context, stage string) string {
	if stage != "runtime" {
		return ""
	}
	var b strings.Builder
	for _, key := range c.ExtensionKeys {
		def, ok := c.ExtensionDefs[key]
		if !ok || strings.TrimSpace(def.Install) == "" {
			continue
		}
		b.WriteString(strings.TrimSpace(def.Install) + "\n")
		if len(def.Env) > 0 {
			keys := make([]string, 0, len(def.Env))
			for k := range def.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				b.WriteString(fmt.Sprintf("ENV %s=%s\n", k, escapeJSON(def.Env[k])))
			}
		}
	}
	return b.String()
}

// packageJSON is the subset of package.json we inspect.
type packageJSON struct {
	Name            string            `json:"name"`
	Main            string            `json:"main"`
	Scripts         map[string]string `json:"scripts"`
	PackageManager  string            `json:"packageManager"`
	Engines         map[string]string `json:"engines"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func (p packageJSON) hasDep(names ...string) bool {
	for _, name := range names {
		if _, ok := p.Dependencies[name]; ok {
			return true
		}
		if _, ok := p.DevDependencies[name]; ok {
			return true
		}
	}
	return false
}

func (p packageJSON) script(name string) string {
	if p.Scripts == nil {
		return ""
	}
	return strings.TrimSpace(p.Scripts[name])
}

func readPackageJSON(c *Context) packageJSON {
	var p packageJSON
	_ = json.Unmarshal([]byte(c.readHint("package.json", 1<<20)), &p)
	return p
}

// nextExportsStatic reports whether next.config.* uses output: 'export', in
// which case `next start` is not available and the built `out/` directory must
// be served as a static site.
func nextExportsStatic(c *Context) bool {
	for _, f := range []string{"next.config.js", "next.config.mjs", "next.config.cjs", "next.config.ts"} {
		if !c.hasFile(f) {
			continue
		}
		// Comments are stripped coarsely so commented-out options do not count.
		src := c.readHint(f, 64<<10)
		src = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(src, "")
		src = regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(src, "")
		if regexp.MustCompile(`output\s*:\s*["']export["']`).MatchString(src) {
			return true
		}
	}
	return false
}

// detectNodeFramework inspects package.json/config files. It reports whether
// the repository is a build-to-static frontend that should be served by nginx
// rather than a long-running Node.js server.
func detectNodeFramework(c *Context) (string, bool) {
	if !c.hasFile("package.json") {
		if c.hasFile("index.html") || hasStaticEntry(c) {
			return "Static site", true
		}
		return "", false
	}
	pkg := readPackageJSON(c)
	buildScript := strings.ToLower(pkg.script("build"))
	startScript := pkg.script("start")

	switch {
	case c.hasFile("next.config.js") || c.hasFile("next.config.mjs") || c.hasFile("next.config.cjs") || c.hasFile("next.config.ts") || pkg.hasDep("next"):
		if nextExportsStatic(c) {
			return "Next.js", true
		}
		return "Next.js", false
	case c.hasFile("nuxt.config.ts") || c.hasFile("nuxt.config.js") || c.hasFile("nuxt.config.mjs") || pkg.hasDep("nuxt"):
		return "Nuxt", false
	case c.hasFile("svelte.config.js") || c.hasFile("svelte.config.mjs") || c.hasFile("svelte.config.ts") || pkg.hasDep("@sveltejs/kit"):
		if pkg.hasDep("@sveltejs/adapter-static") {
			return "SvelteKit", true
		}
		return "SvelteKit", false
	case c.hasFile("angular.json") || pkg.hasDep("@angular/core") || strings.Contains(buildScript, "ng build"):
		return "Angular", true
	case c.hasFile("astro.config.mjs") || c.hasFile("astro.config.ts") || c.hasFile("astro.config.js") || pkg.hasDep("astro") || strings.Contains(buildScript, "astro build"):
		return "Astro", true
	case c.hasFile("gatsby-config.js") || c.hasFile("gatsby-config.ts") || c.hasFile("gatsby-config.mjs") || pkg.hasDep("gatsby") || strings.Contains(buildScript, "gatsby build"):
		return "Gatsby", true
	case c.hasFile("vue.config.js") || c.hasFile("vue.config.ts") || pkg.hasDep("@vue/cli-service") || strings.Contains(buildScript, "vue-cli-service build"):
		return "Vue CLI", true
	case pkg.hasDep("react-scripts") || strings.Contains(buildScript, "react-scripts build"):
		return "Create React App", true
	case c.hasFile("vite.config.ts") || c.hasFile("vite.config.js") || c.hasFile("vite.config.mjs") || c.hasFile("vite.config.mts") || pkg.hasDep("vite") || strings.Contains(buildScript, "vite build"):
		return "Vite", true
	case pkg.hasDep("@nestjs/core"):
		return "NestJS", false
	case pkg.hasDep("express", "fastify", "koa", "hono", "@hapi/hapi", "restify"):
		return "", false
	}

	if startScript != "" || pkg.Main != "" || c.hasNodeEntryFile() {
		return "", false
	}
	if buildScript != "" {
		// A JS project that only builds is almost always a static frontend.
		return "Static site", true
	}
	if c.hasFile("index.html") || hasStaticEntry(c) {
		return "Static site", true
	}
	return "", false
}

var nodeEntryCandidates = []string{
	"server.js", "app.js", "index.js", "main.js", "bot.js", "worker.js",
	"server.mjs", "app.mjs", "index.mjs", "main.mjs", "bot.mjs",
	"server.cjs", "index.cjs", "main.cjs", "bot.cjs",
	"src/index.js", "src/server.js", "src/main.js", "src/bot.js", "src/worker.js",
	"src/index.mjs", "src/bot.mjs", "src/index.ts", "src/bot.ts", "src/main.ts",
	"bot/index.js", "bot/index.mjs",
}

func (c *Context) hasNodeEntryFile() bool {
	for _, f := range nodeEntryCandidates {
		if c.hasFile(f) {
			return true
		}
	}
	return false
}

func staticFramework(c *Context) string {
	if c.hasFile("package.json") {
		if fw, _ := detectNodeFramework(c); fw != "" {
			return fw
		}
	}
	return "Static site"
}

func staticPublishDir(c *Context, framework string) string {
	if c.PublishDirectory != "" {
		p := strings.Trim(filepath.ToSlash(strings.TrimSpace(c.PublishDirectory)), "/")
		if p != "" && p != "." && !strings.Contains(p, "..") {
			return p
		}
	}
	switch framework {
	case "Vite", "Vue CLI", "Astro", "Parcel":
		return "dist"
	case "Create React App":
		return "build"
	case "Angular":
		return "dist"
	case "Gatsby":
		return "public"
	case "SvelteKit":
		return "build"
	case "Next.js":
		return "out"
	}
	for _, cand := range []string{"dist", "build", "out", "public"} {
		if c.hasFile(cand + "/index.html") {
			return cand
		}
	}
	return ""
}

// pythonCandidateFiles are the conventional module locations scanned for an
// ASGI/WSGI application object or factory. Order matters: root-level modules
// win over nested ones.
var pythonCandidateFiles = []string{
	"main.py", "app.py", "server.py", "wsgi.py", "asgi.py",
	"src/main.py", "src/app.py", "app/main.py", "api/main.py",
	"backend/main.py", "backend/app/main.py",
}

var (
	fastapiAppRe   = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*(?::[^=\n]+)?=\s*(?:fastapi\.)?FastAPI\s*\(`)
	flaskAppRe     = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*(?::[^=\n]+)?=\s*Flask\s*\(`)
	flaskFactoryRe = regexp.MustCompile(`(?m)^def\s+create_app\s*\(`)
)

func pythonFramework(c *Context) string {
	if c.hasFile("manage.py") {
		return "Django"
	}
	for _, rel := range pythonCandidateFiles {
		if !c.hasFile(rel) {
			continue
		}
		content := c.readHint(rel, 64<<10)
		lower := strings.ToLower(content)
		if fastapiAppRe.MatchString(content) || strings.Contains(lower, "fastapi(") {
			return "FastAPI"
		}
		if flaskAppRe.MatchString(content) || strings.Contains(lower, "flask(") {
			return "Flask"
		}
	}
	deps := strings.ToLower(c.readText(128<<10, "requirements.txt", "pyproject.toml", "Pipfile"))
	switch {
	case strings.Contains(deps, "fastapi"):
		return "FastAPI"
	case strings.Contains(deps, "django"):
		return "Django"
	case strings.Contains(deps, "flask"):
		return "Flask"
	}
	return ""
}

func phpFramework(c *Context) string {
	if c.hasFile("artisan") {
		return "Laravel"
	}
	if c.hasFile("bin/console") {
		return "Symfony"
	}
	return ""
}

func javaFramework(c *Context) string {
	if c.hasFile("pom.xml") {
		return "Maven"
	}
	if c.hasFile("build.gradle") || c.hasFile("build.gradle.kts") {
		return "Gradle"
	}
	return ""
}

// GenerateDockerfile renders a Dockerfile for the detected buildpack runtime.
func GenerateDockerfile(c *Context) (string, error) {
	det := Detect(c)
	if det.Runtime == "unknown" || det.Runtime == "" {
		return "", errors.New("L0wkey buildpack: could not detect a supported runtime. Add a Dockerfile or choose a runtime manually")
	}
	c.RuntimeHint = det.Runtime
	if err := validateCommands(c); err != nil {
		return "", err
	}
	port := c.Port
	if port <= 0 || port > 65535 {
		port = 3000
	}
	var df string
	var err error
	switch det.Runtime {
	case "node":
		df, err = nodeDockerfile(c, port, "node")
	case "bun":
		df, err = nodeDockerfile(c, port, "bun")
	case "python":
		df, err = pythonDockerfile(c, port)
	case "php":
		df, err = phpDockerfile(c, port)
	case "go":
		df, err = goDockerfile(c, port)
	case "rust":
		df, err = rustDockerfile(c, port)
	case "java":
		df, err = javaDockerfile(c, port)
	case "ruby":
		df, err = rubyDockerfile(c, port)
	case "dotnet":
		df, err = dotnetDockerfile(c, port)
	case "static":
		df, err = staticDockerfile(c, port, det)
	default:
		return "", fmt.Errorf("L0wkey buildpack: runtime %q is not supported", det.Runtime)
	}
	if err != nil {
		return "", err
	}
	// No "# syntax=" directive on purpose: the generated Dockerfiles only use
	// features of BuildKit's built-in frontend, so builds never depend on
	// pulling docker/dockerfile from Docker Hub before they can start.
	header := "# Generated by the L0wkey buildpack — edit source files or choose a Dockerfile for full control.\n"
	return header + df, nil
}

func nodePackageManager(c *Context) string {
	switch {
	case c.hasFile("pnpm-lock.yaml"):
		return "pnpm"
	case c.hasFile("yarn.lock"):
		return "yarn"
	case c.hasFile("bun.lockb") || c.hasFile("bun.lock"):
		return "bun"
	}
	if pm := strings.TrimSpace(readPackageJSON(c).PackageManager); pm != "" {
		if m := packageManagerRe.FindStringSubmatch(pm); len(m) == 3 {
			return m[1]
		}
	}
	return "npm"
}

func corepackSetup(pm string) string {
	switch pm {
	case "pnpm":
		return "corepack enable && corepack prepare pnpm@latest --activate"
	case "yarn":
		return "corepack enable && corepack prepare yarn@stable --activate"
	}
	return ""
}

func nodeImage(c *Context, runtime, pm string) string {
	if runtime == "bun" || pm == "bun" {
		return "oven/bun:" + versionOr(c.Version, "1") + "-slim"
	}
	return "node:" + detectNodeVersion(c) + "-bookworm-slim"
}

func nodeInstallRun(c *Context, pm, override string) string {
	if override != "" {
		if cp := corepackSetup(pm); cp != "" {
			return "RUN " + cp + " && " + override
		}
		return "RUN " + override
	}
	switch pm {
	case "pnpm":
		return "RUN " + corepackSetup(pm) + " && (pnpm install --frozen-lockfile || pnpm install)"
	case "yarn":
		return "RUN " + corepackSetup(pm) + " && yarn install"
	case "bun":
		return "RUN bun install"
	default:
		if c.hasFile("package-lock.json") {
			return "RUN npm ci --no-audit --no-fund"
		}
		return "RUN npm install --no-audit --no-fund"
	}
}

func nodeRunCmd(pm, script string) string {
	switch pm {
	case "pnpm":
		return "pnpm run " + script
	case "yarn":
		return "yarn run " + script
	case "bun":
		return "bun run " + script
	default:
		return "npm run " + script
	}
}

func nodeDefaultBuild(c *Context, pm string, pkg packageJSON, override string) string {
	if override != "" {
		return override
	}
	if pkg.script("build") == "" {
		return ""
	}
	return nodeRunCmd(pm, "build")
}

func nodeDefaultStart(c *Context, pm string, pkg packageJSON, framework string) (string, error) {
	if pkg.script("start") != "" {
		return nodeRunCmd(pm, "start"), nil
	}
	run := "node"
	if pm == "bun" {
		run = "bun"
	}
	switch framework {
	case "SvelteKit":
		// @sveltejs/adapter-node emits a self-contained server at build/index.js.
		if pm == "bun" {
			return "bun ./build/index.js", nil
		}
		return "node build", nil
	case "Nuxt":
		// Nuxt 3+ emits a standalone Node server at .output/server/index.mjs.
		return run + " .output/server/index.mjs", nil
	}
	if main := strings.TrimSpace(pkg.Main); main != "" {
		return run + " " + main, nil
	}
	for _, cand := range nodeEntryCandidates {
		if c.hasFile(cand) {
			// TypeScript entry files need an installed runtime loader.
			if strings.HasSuffix(cand, ".ts") {
				if pkg.hasDep("tsx") {
					return "npx tsx " + cand, nil
				}
				if pkg.hasDep("ts-node") {
					return "npx ts-node " + cand, nil
				}
				continue
			}
			return run + " " + cand, nil
		}
	}
	return "", errors.New("L0wkey buildpack: could not determine a start command for this Node.js app. Set a start command in Build & Runtime")
}

func nodeDockerfile(c *Context, port int, runtime string) (string, error) {
	pkg := readPackageJSON(c)
	framework, _ := detectNodeFramework(c)
	pm := nodePackageManager(c)
	if runtime == "bun" {
		pm = "bun"
	}
	baseImage := nodeImage(c, runtime, pm)
	installStep := nodeInstallRun(c, pm, c.InstallCommand)
	buildCmd := nodeDefaultBuild(c, pm, pkg, c.BuildCommand)
	startCmd := c.StartCommand
	if startCmd == "" {
		var err error
		startCmd, err = nodeDefaultStart(c, pm, pkg, framework)
		if err != nil {
			return "", err
		}
	}

	var b strings.Builder
	b.WriteString("FROM " + baseImage + " AS build\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("ENV NEXT_TELEMETRY_DISABLED=1 COREPACK_ENABLE_DOWNLOAD_PROMPT=0\n")
	b.WriteString("COPY . .\n")
	b.WriteString(installStep + "\n")
	if buildCmd != "" {
		b.WriteString("RUN " + buildCmd + "\n")
	}
	b.WriteString("\nFROM " + baseImage + " AS runtime\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV NODE_ENV=production PORT=%d COREPACK_ENABLE_DOWNLOAD_PROMPT=0\n", port))
	// Package-manager shims must exist in the runtime image when the start
	// command invokes pnpm/yarn (the build stage binaries are not copied over).
	if pm == "pnpm" || pm == "yarn" {
		b.WriteString("RUN " + corepackSetup(pm) + "\n")
	}
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	// COPY --chown only changes the ownership of copied files; the existing
	// /app directory itself stays root-owned, which breaks apps that write to
	// their working directory (uploads, SQLite, caches) as the non-root user.
	b.WriteString("RUN chown 1000:1000 /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func pythonInstallStep(c *Context) string {
	if c.InstallCommand != "" {
		return "RUN " + c.InstallCommand
	}
	switch {
	case c.hasFile("requirements.txt") && c.hasFile("pyproject.toml"):
		return "RUN pip install --no-cache-dir -r requirements.txt && pip install --no-cache-dir ."
	case c.hasFile("requirements.txt"):
		return "RUN pip install --no-cache-dir -r requirements.txt"
	case c.hasFile("pyproject.toml"):
		return "RUN pip install --no-cache-dir ."
	case c.hasFile("Pipfile"):
		// Pipenv installs into the active environment (--system), which is the
		// /opt/venv that gets copied to the runtime stage. --deploy is only valid
		// when a Pipfile.lock exists.
		return "RUN pip install --no-cache-dir pipenv && if [ -f Pipfile.lock ]; then pipenv install --deploy --system; else pipenv install --system --skip-lock; fi"
	}
	return "RUN true"
}

func pythonStartCommand(c *Context, framework string, port int) (string, error) {
	if framework == "Django" && c.hasFile("manage.py") {
		return fmt.Sprintf("python manage.py runserver 0.0.0.0:%d --noreload", port), nil
	}
	moduleRef := func(rel string) (dir, mod, prefix string) {
		dir = path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		mod = strings.TrimSuffix(path.Base(rel), ".py")
		prefix = mod
		if dir != "" {
			prefix = strings.ReplaceAll(dir, "/", ".") + "." + mod
		}
		return dir, mod, prefix
	}
	if framework == "FastAPI" {
		for _, rel := range pythonCandidateFiles {
			if !c.hasFile(rel) {
				continue
			}
			content := c.readHint(rel, 64<<10)
			if m := fastapiAppRe.FindStringSubmatch(content); len(m) == 2 {
				dir, mod, _ := moduleRef(rel)
				cmd := fmt.Sprintf("uvicorn %s:%s --host 0.0.0.0 --port %d", mod, m[1], port)
				if dir != "" {
					cmd += " --app-dir " + dir
				}
				return cmd, nil
			}
		}
		// FastAPI detected (from dependencies or source hints) without a
		// recognisable instantiation: assume the conventional app object.
		for _, rel := range []string{"main.py", "app.py", "src/main.py", "app/main.py"} {
			if c.hasFile(rel) {
				dir, mod, _ := moduleRef(rel)
				cmd := fmt.Sprintf("uvicorn %s:app --host 0.0.0.0 --port %d", mod, port)
				if dir != "" {
					cmd += " --app-dir " + dir
				}
				return cmd, nil
			}
		}
	}
	if framework == "Flask" {
		for _, rel := range pythonCandidateFiles {
			if !c.hasFile(rel) {
				continue
			}
			content := c.readHint(rel, 64<<10)
			_, _, prefix := moduleRef(rel)
			if m := flaskAppRe.FindStringSubmatch(content); len(m) == 2 {
				return fmt.Sprintf("flask --app %s:%s run --host=0.0.0.0 --port=%d", prefix, m[1], port), nil
			}
			if flaskFactoryRe.MatchString(content) {
				return fmt.Sprintf("flask --app %s:create_app run --host=0.0.0.0 --port=%d", prefix, port), nil
			}
		}
	}
	if cmd := pythonEntryCommand(c); cmd != "" {
		return cmd, nil
	}
	return "", errors.New("L0wkey buildpack: could not determine a start command for this Python app. Set a start command in Build & Runtime")
}

// pythonEntryCandidates are conventional entry scripts for Python web apps and
// long-running bots/workers. Order matters: root-level entries win.
var pythonEntryCandidates = []string{
	"main.py", "bot.py", "run.py", "start.py", "worker.py", "app.py", "server.py",
	"telegram_bot.py", "discord_bot.py", "shop_bot.py", "commerce_bot.py",
	"src/main.py", "src/bot.py", "src/app.py", "src/worker.py",
}

var pythonNestedEntryCandidates = []string{
	"bot/main.py", "app/main.py", "backend/main.py", "api/main.py", "backend/app/main.py",
}

var pythonMainGuardRe = regexp.MustCompile(`(?m)^if\s+__name__\s*==\s*['"]__main__['"]\s*:`)

func pythonEntryCommand(c *Context) string {
	for _, cand := range pythonEntryCandidates {
		if c.hasFile(cand) {
			return "python " + cand
		}
	}
	for _, pkg := range []string{"bot", "worker", "app"} {
		if c.hasFile(pkg + "/__main__.py") {
			return "python -m " + pkg
		}
	}
	for _, cand := range pythonNestedEntryCandidates {
		if c.hasFile(cand) {
			return "python " + cand
		}
	}
	// Fall back to a root-level script with an explicit __main__ guard (for
	// example auto_bot.py or order_bot.py).
	var found []string
	for _, f := range c.Files {
		if strings.Contains(f, "/") || !strings.HasSuffix(strings.ToLower(f), ".py") {
			continue
		}
		lower := strings.ToLower(f)
		if lower == "setup.py" || lower == "conftest.py" || strings.HasPrefix(lower, "test_") || strings.HasSuffix(lower, "_test.py") {
			continue
		}
		if pythonMainGuardRe.MatchString(c.readHint(f, 64<<10)) {
			found = append(found, f)
		}
	}
	if len(found) > 0 {
		sort.Strings(found)
		return "python " + found[0]
	}
	return ""
}

func pythonDockerfile(c *Context, port int) (string, error) {
	ver := detectPythonVersion(c)
	framework := pythonFramework(c)
	install := pythonInstallStep(c)
	startCmd := c.StartCommand
	if startCmd == "" {
		var err error
		startCmd, err = pythonStartCommand(c, framework, port)
		if err != nil {
			return "", err
		}
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM python:%s-slim AS build\n", ver))
	b.WriteString("ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1\n")
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends build-essential libpq-dev libffi-dev libssl-dev && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("RUN python -m venv /opt/venv\n")
	b.WriteString("ENV PATH=\"/opt/venv/bin:$PATH\"\n")
	usesPlaywright := pythonUsesPlaywright(c)
	if usesPlaywright {
		// Automation bots with playwright need the browser binary baked into the
		// image; runtime system libraries are installed in the runtime stage.
		b.WriteString("ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright\n")
	}
	b.WriteString("COPY . .\n")
	b.WriteString(install + "\n")
	switch framework {
	case "FastAPI":
		b.WriteString("RUN python -c \"import fastapi, uvicorn\" 2>/dev/null || pip install --no-cache-dir fastapi 'uvicorn[standard]'\n")
	case "Flask":
		b.WriteString("RUN python -c \"import flask\" 2>/dev/null || pip install --no-cache-dir flask\n")
	case "Django":
		b.WriteString("RUN python -c \"import django\" 2>/dev/null || pip install --no-cache-dir django\n")
	}
	if usesPlaywright {
		b.WriteString("RUN python -m playwright install chromium\n")
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM python:%s-slim AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libpq5 && rm -rf /var/lib/apt/lists/*\n")
	if usesPlaywright {
		b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libcups2 libdrm2 libxkbcommon0 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libasound2 libpango-1.0-0 libcairo2 fonts-liberation fonts-noto-color-emoji && rm -rf /var/lib/apt/lists/*\n")
	}
	b.WriteString("ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1\n")
	b.WriteString("ENV PATH=\"/opt/venv/bin:$PATH\" PYTHONPATH=/app\n")
	if usesPlaywright {
		b.WriteString("ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright\n")
	}
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString("WORKDIR /app\n")
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /opt/venv /opt/venv\n")
	if usesPlaywright {
		b.WriteString("COPY --from=build /ms-playwright /ms-playwright\n")
	}
	b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	b.WriteString("RUN chown 1000:1000 /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func pythonUsesPlaywright(c *Context) bool {
	deps := strings.ToLower(c.readText(128<<10, "requirements.txt", "pyproject.toml", "Pipfile"))
	return strings.Contains(deps, "playwright")
}

func phpDockerfile(c *Context, port int) (string, error) {
	ver := detectPHPVersion(c)
	laravel := c.hasFile("artisan")
	startCmd := c.StartCommand
	if startCmd == "" {
		switch {
		case laravel:
			// Start PHP's built-in server directly with Laravel's router script
			// instead of `php artisan serve`: the artisan command re-spawns the
			// server with a filtered environment, dropping container variables
			// such as the SESSION_DRIVER/CACHE_STORE defaults set above, while
			// the router script serves every route from public/ in-process.
			// The router script resolves index.php relative to the working
			// directory, so run it from public/.
			startCmd = fmt.Sprintf("if [ -f vendor/laravel/framework/src/Illuminate/Foundation/resources/server.php ]; then cd public && exec php -S 0.0.0.0:%d ../vendor/laravel/framework/src/Illuminate/Foundation/resources/server.php; else exec php artisan serve --host=0.0.0.0 --port=%d; fi", port, port)
		case c.hasFile("public/index.php"):
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d -t public", port)
		default:
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d", port)
		}
	}
	// --ignore-platform-reqs keeps the Composer install independent of the
	// build stage's PHP build/extensions; the real extensions are installed in
	// the runtime stage below, which matches the app's own PHP version.
	composerInstall := "composer install --no-dev --no-interaction --prefer-dist --optimize-autoloader --no-scripts --ignore-platform-reqs"
	if c.InstallCommand != "" {
		composerInstall = c.InstallCommand
	}
	hasComposer := c.hasFile("composer.json") || c.InstallCommand != ""

	// Frontend asset build (Vite, Mix, Tailwind). Laravel projects often need
	// Composer's vendor/ directory during the asset build: Filament's Tailwind
	// preset and CSS live in vendor/filament, Blade icon packages are imported
	// from vendor, and Vite plugins (for example Wayfinder) shell out to
	// `php artisan`. Composer, PHP and Node therefore run in the same build
	// stage: PHP (the app's own version) is the base, Node/npm are copied from
	// the official image.
	pkg := readPackageJSON(c)
	hasAssets := c.hasFile("package.json") && (pkg.script("build") != "" || c.BuildCommand != "")
	needsBuildStage := hasComposer || hasAssets

	var b strings.Builder
	if needsBuildStage {
		pm := nodePackageManager(c)
		if hasAssets {
			b.WriteString("FROM node:22-bookworm-slim AS node\n")
			if pm == "bun" {
				b.WriteString("FROM oven/bun:1-slim AS bun\n")
			}
		}
		b.WriteString(fmt.Sprintf("FROM php:%s-cli AS build\n", ver))
		if hasComposer || hasAssets {
			// Extensions commonly needed while running Composer and
			// `php artisan` during the asset build. Placed before COPY so the
			// compiled layer stays cached across deployments.
			b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libicu-dev libzip-dev unzip && docker-php-ext-install -j\"$(nproc)\" intl zip && rm -rf /var/lib/apt/lists/*\n")
		}
		if hasAssets {
			b.WriteString("COPY --from=node /usr/local/bin/ /usr/local/bin/\n")
			b.WriteString("COPY --from=node /usr/local/lib/node_modules/ /usr/local/lib/node_modules/\n")
			if pm == "bun" {
				b.WriteString("COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun\n")
			}
		}
		if hasComposer {
			b.WriteString("COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer\n")
		}
		b.WriteString("WORKDIR /app\n")
		// Big Laravel dependency trees regularly exceed PHP's default memory
		// limit and big Vite/Tailwind builds need a predictable Node heap.
		b.WriteString("ENV COMPOSER_MEMORY_LIMIT=-1 COMPOSER_ALLOW_SUPERUSER=1")
		if hasAssets {
			b.WriteString(" COREPACK_ENABLE_DOWNLOAD_PROMPT=0 NODE_OPTIONS=--max-old-space-size=2048")
		}
		b.WriteString("\n")
		b.WriteString("COPY . .\n")
		if hasComposer {
			// vendor/ must exist before the asset build below.
			b.WriteString("RUN " + composerInstall + "\n")
		}
		if hasAssets {
			assetInstall := nodeInstallRun(c, pm, "")
			assetBuild := nodeDefaultBuild(c, pm, pkg, c.BuildCommand)
			if assetBuild == "" && pkg.script("build") != "" {
				assetBuild = nodeRunCmd(pm, "build")
			}
			b.WriteString(assetInstall + "\n")
			if assetBuild != "" {
				b.WriteString("RUN " + assetBuild + "\n")
			}
			// node_modules is only needed for the build itself.
			b.WriteString("RUN rm -rf node_modules\n")
		}
		b.WriteString("\n")
	}

	b.WriteString(fmt.Sprintf("FROM php:%s-cli AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libzip-dev libonig-dev libxml2-dev libicu-dev libpq-dev libpng-dev libjpeg62-turbo-dev libfreetype6-dev unzip && docker-php-ext-configure gd --with-jpeg --with-freetype && docker-php-ext-install -j\"$(nproc)\" pdo_mysql pdo_pgsql mbstring bcmath zip intl exif pcntl gd && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	// The PHP built-in server is single-process unless workers are requested;
	// four workers keep a real application responsive for concurrent requests.
	b.WriteString("ENV PORT=" + fmt.Sprint(port) + " PHP_CLI_SERVER_WORKERS=4 COMPOSER_MEMORY_LIMIT=-1 COMPOSER_ALLOW_SUPERUSER=1\n")
	// Runtime extensions (skip composer, already copied below).
	c2 := *c
	c2.ExtensionKeys = nil
	for _, k := range c.ExtensionKeys {
		if k != "composer" {
			c2.ExtensionKeys = append(c2.ExtensionKeys, k)
		}
	}
	b.WriteString(extBlock(&c2, "runtime"))
	if hasComposer {
		b.WriteString("COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer\n")
	}
	if needsBuildStage {
		// Includes Composer's vendor/ and the built public/ assets.
		b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	} else {
		b.WriteString("COPY --chown=1000:1000 . /app\n")
	}
	b.WriteString("RUN chown 1000:1000 /app\n")
	if laravel {
		// Laravel needs an application key even for its first request, and the
		// framework defaults to database-backed sessions/cache which need a
		// database the app may not have. Generate a key at build time when the
		// project does not ship one and use file/sync defaults that work without
		// a database; runtime env vars (panel) override these defaults.
		b.WriteString("RUN mkdir -p storage/app/public storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache && " +
			"([ -f .env ] || cp .env.example .env 2>/dev/null || touch .env) && " +
			"(grep -q '^APP_KEY=base64:' .env || php artisan key:generate --force --no-interaction) && " +
			"(php artisan package:discover --ansi || true) && " +
			"(php artisan storage:link --no-interaction || true) && chown -R 1000:1000 storage bootstrap/cache\n")
		b.WriteString("ENV SESSION_DRIVER=file CACHE_STORE=file QUEUE_CONNECTION=sync\n")
	}
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func goBuildTarget(c *Context) string {
	if c.hasFile("main.go") {
		return "."
	}
	seen := map[string]bool{}
	var candidates []string
	for _, f := range c.Files {
		if path.Base(f) != "main.go" || strings.Count(f, "/") > 4 {
			continue
		}
		dir := path.Dir(f)
		if dir == "." {
			return "."
		}
		if !seen[dir] {
			seen[dir] = true
			candidates = append(candidates, "./"+dir)
		}
	}
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "."
}

var cgoImportRe = regexp.MustCompile(`(?m)^\s*(?:import\s+)?"C"(?:\s*//.*)?\s*$`)

// goNeedsCGO reports whether the project imports C or a cgo-only package, in
// which case the build must keep cgo enabled and the golang image's gcc is used.
func goNeedsCGO(c *Context) bool {
	if strings.Contains(c.readHint("go.mod", 64<<10), "github.com/mattn/go-sqlite3") {
		return true
	}
	checked := 0
	for _, f := range c.Files {
		if checked >= 300 {
			break
		}
		lf := strings.ToLower(f)
		if !strings.HasSuffix(lf, ".go") || strings.HasSuffix(lf, "_test.go") {
			continue
		}
		checked++
		if cgoImportRe.MatchString(c.readHint(f, 32<<10)) {
			return true
		}
	}
	return false
}

func goDockerfile(c *Context, port int) (string, error) {
	ver := detectGoVersion(c)
	cgo := "0"
	if goNeedsCGO(c) {
		cgo = "1"
	}
	build := c.BuildCommand
	if build == "" {
		build = fmt.Sprintf("CGO_ENABLED=%s GOOS=linux go build -ldflags=\"-s -w\" -o /out/app %s", cgo, goBuildTarget(c))
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM golang:%s-bookworm AS build\n", ver))
	b.WriteString("WORKDIR /src\n")
	b.WriteString("COPY . .\n")
	b.WriteString("RUN go mod download || true\n")
	b.WriteString("RUN " + build + "\n")
	b.WriteString("RUN rm -rf /src/.git\n")
	b.WriteString("\nFROM debian:bookworm-slim AS runtime\n")
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d HOST=0.0.0.0\n", port))
	b.WriteString(extBlock(c, "runtime"))
	// Keep the project's runtime assets (templates, static files, configs) next
	// to the binary so Go web apps can serve them from relative paths, and the
	// binary itself supports API servers, web apps and long-running bots.
	b.WriteString("COPY --from=build --chown=1000:1000 /src /app\n")
	b.WriteString("COPY --from=build /out/app /app/app\n")
	b.WriteString("RUN chown 1000:1000 /app\n")
	b.WriteString("EXPOSE " + fmt.Sprint(port) + "\n")
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"/app/app\"]\n")
	}
	return b.String(), nil
}

var cargoNameRe = regexp.MustCompile(`(?m)^\s*name\s*=\s*"([A-Za-z0-9_-]+)"`)

func rustDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "1")
	bin := "app"
	toml := c.readHint("Cargo.toml", 64<<10)
	if i := strings.Index(toml, "[package]"); i >= 0 {
		if m := cargoNameRe.FindStringSubmatch(toml[i:]); len(m) == 2 {
			bin = m[1]
		}
	}
	build := c.BuildCommand
	if build == "" {
		build = "cargo build --release"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM rust:%s-bookworm AS build\n", ver))
	b.WriteString("WORKDIR /src\n")
	b.WriteString("COPY . .\n")
	b.WriteString("RUN " + build + "\n")
	b.WriteString("\nFROM debian:bookworm-slim AS runtime\n")
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString(fmt.Sprintf("COPY --from=build /src/target/release/%s /app/app\n", bin))
	b.WriteString("EXPOSE " + fmt.Sprint(port) + "\n")
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"/app/app\"]\n")
	}
	return b.String(), nil
}

func javaDockerfile(c *Context, port int) (string, error) {
	ver := detectJavaVersion(c)
	var b strings.Builder
	if c.hasFile("pom.xml") {
		build := c.BuildCommand
		if build == "" {
			build = "mvn -B -DskipTests package"
		}
		b.WriteString(fmt.Sprintf("FROM maven:3-eclipse-temurin-%s AS build\n", ver))
		b.WriteString("WORKDIR /src\nCOPY . .\n")
		b.WriteString("RUN " + build + "\n")
		b.WriteString("RUN mkdir -p /out && cp \"$(find target -maxdepth 1 -name '*.jar' ! -name '*-plain.jar' ! -name '*-sources.jar' ! -name 'original-*.jar' | head -n1)\" /out/app.jar\n")
	} else {
		build := c.BuildCommand
		if build == "" {
			build = "gradle build -x test --no-daemon"
		}
		b.WriteString(fmt.Sprintf("FROM gradle:8-jdk%s AS build\n", ver))
		b.WriteString("WORKDIR /src\nCOPY . .\n")
		b.WriteString("RUN " + build + "\n")
		b.WriteString("RUN mkdir -p /out && cp \"$(find build/libs -maxdepth 1 -name '*.jar' ! -name '*-plain.jar' ! -name '*-sources.jar' | head -n1)\" /out/app.jar\n")
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM eclipse-temurin:%s-jre AS runtime\n", ver))
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d SERVER_PORT=%d\n", port, port))
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /out/app.jar /app/app.jar\n")
	b.WriteString("EXPOSE " + fmt.Sprint(port) + "\n")
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"sh\", \"-c\", \"exec java $JAVA_OPTS -jar /app/app.jar\"]\n")
	}
	return b.String(), nil
}

func rubyDockerfile(c *Context, port int) (string, error) {
	ver := detectRubyVersion(c)
	startCmd := c.StartCommand
	if startCmd == "" {
		switch {
		case c.hasFile("config/application.rb"):
			startCmd = fmt.Sprintf("bundle exec rails server -b 0.0.0.0 -p %d", port)
		case c.hasFile("config.ru"):
			// Rack apps (including modular Sinatra apps that also ship an app.rb
			// defining the application class) are started through config.ru.
			startCmd = fmt.Sprintf("bundle exec rackup -o 0.0.0.0 -p %d", port)
		case c.hasFile("app.rb"):
			startCmd = "bundle exec ruby app.rb"
		default:
			return "", errors.New("L0wkey buildpack: could not determine a start command for this Ruby app. Set a start command in Build & Runtime")
		}
	}
	install := c.InstallCommand
	if install == "" {
		install = "bundle config set --local path vendor/bundle && bundle install"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM ruby:%s-slim AS build\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends build-essential libpq-dev libyaml-dev libssl-dev && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\nCOPY . .\n")
	b.WriteString("RUN " + install + "\n")
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM ruby:%s-slim AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libpq5 libyaml-0-2 && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("ENV RAILS_ENV=production RACK_ENV=production PORT=" + fmt.Sprint(port) + "\n")
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /usr/local/bundle /usr/local/bundle\n")
	b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	b.WriteString("RUN chown 1000:1000 /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func dotnetDockerfile(c *Context, port int) (string, error) {
	ver := detectDotnetVersion(c)
	build := c.BuildCommand
	if build == "" {
		build = `dotnet publish "$(find . -maxdepth 4 -name '*.csproj' | head -n1)" -c Release -o /out`
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM mcr.microsoft.com/dotnet/sdk:%s AS build\n", ver))
	b.WriteString("WORKDIR /src\nCOPY . .\n")
	b.WriteString("RUN " + build + "\n")
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM mcr.microsoft.com/dotnet/aspnet:%s AS runtime\n", ver))
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV ASPNETCORE_URLS=http://+:%d PORT=%d\n", port, port))
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /out /app\n")
	b.WriteString("RUN chown 1000:1000 /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"sh\", \"-c\", \"ENTRY=$(basename $(find /app -maxdepth 1 -name '*.runtimeconfig.json' | head -n1) .runtimeconfig.json); exec dotnet /app/$ENTRY.dll\"]\n")
	}
	return b.String(), nil
}

func staticDockerfile(c *Context, port int, det Detection) (string, error) {
	framework := det.Framework
	if framework == "" {
		framework = staticFramework(c)
	}
	publish := strings.Trim(strings.TrimSpace(det.PublishDirectory), "/")
	if publish == "" {
		publish = staticPublishDir(c, framework)
	}
	pkg := readPackageJSON(c)
	buildScript := pkg.script("build")
	pm := nodePackageManager(c)
	buildCmd := nodeDefaultBuild(c, pm, pkg, c.BuildCommand)
	if buildCmd == "" && c.BuildCommand == "" {
		switch framework {
		case "Vite", "Vue CLI", "SvelteKit":
			buildCmd = "npx vite build"
		case "Create React App":
			buildCmd = "npx react-scripts build"
		case "Angular":
			buildCmd = "npx ng build"
		case "Astro":
			buildCmd = "npx astro build"
		case "Gatsby":
			buildCmd = "npx gatsby build"
		}
	}
	buildNeeded := c.BuildCommand != "" || buildScript != "" || buildCmd != ""

	var b strings.Builder
	if buildNeeded {
		baseImage := nodeImage(c, "node", pm)
		installStep := nodeInstallRun(c, pm, c.InstallCommand)
		b.WriteString("FROM " + baseImage + " AS build\n")
		b.WriteString("WORKDIR /app\n")
		b.WriteString("ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0\n")
		b.WriteString("COPY . .\n")
		b.WriteString(installStep + "\n")
		if buildCmd != "" {
			b.WriteString("RUN " + buildCmd + "\n")
		}
		quoted := shQuote(publish)
		// Pick the configured publish directory or the conventional build
		// output folders, then flatten nested framework output (Angular etc.)
		// so index.html sits at the web root.
		b.WriteString("RUN set -e; mkdir -p /out; " +
			"if [ -n " + quoted + " ] && [ -d " + quoted + " ]; then src=" + quoted + "; " +
			"elif [ -d dist ]; then src=dist; " +
			"elif [ -d build ]; then src=build; " +
			"elif [ -d out ]; then src=out; " +
			"elif [ -d public ] && [ -f public/index.html ]; then src=public; " +
			"else src=.; fi; " +
			"if [ \"$src\" = \".\" ]; then cp -a ./. /out/ && rm -rf /out/node_modules /out/.git; else cp -a \"$src\"/. /out/; fi; " +
			"if [ ! -f /out/index.html ]; then f=$(find /out -maxdepth 4 -name index.html | head -n1); " +
			"if [ -n \"$f\" ]; then d=$(dirname \"$f\"); mkdir -p /out2; cp -a \"$d\"/. /out2/; rm -rf /out; mv /out2 /out; fi; fi\n")
		b.WriteString("\nFROM nginxinc/nginx-unprivileged:1-alpine AS runtime\n")
		b.WriteString("WORKDIR /usr/share/nginx/html\n")
		b.WriteString("COPY --from=build --chown=1000:1000 /out /usr/share/nginx/html\n")
	} else {
		src := "."
		if publish != "" && (c.hasPrefix(publish+"/") || c.hasFile(publish)) {
			src = publish
		}
		b.WriteString("FROM nginxinc/nginx-unprivileged:1-alpine AS runtime\n")
		b.WriteString("WORKDIR /usr/share/nginx/html\n")
		if src == "." {
			b.WriteString("COPY --chown=1000:1000 . /usr/share/nginx/html\n")
		} else {
			b.WriteString("COPY --chown=1000:1000 " + src + " /usr/share/nginx/html\n")
		}
	}
	// Bake the site configuration with the fixed container port into the image.
	// Using the image's runtime template mechanism would require the container
	// user (1000:1000 by default) to write into /etc/nginx/conf.d, which fails
	// for non-root runtime users.
	b.WriteString(fmt.Sprintf("RUN mkdir -p /etc/nginx/conf.d && rm -f /etc/nginx/conf.d/default.conf && printf 'server {\\n  listen %d;\\n  root /usr/share/nginx/html;\\n  index index.html;\\n  location / {\\n    try_files $uri $uri/ /index.html;\\n  }\\n}\\n' > /etc/nginx/conf.d/default.conf\n", port))
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	return b.String(), nil
}
