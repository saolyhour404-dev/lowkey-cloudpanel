// Package buildpack detects application runtimes from repository files and
// generates multi-stage Dockerfiles (the "L0wkey buildpack") for repos that do
// not ship their own Dockerfile.
package buildpack

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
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
	b, _ := json.Marshal(s)
	return string(b)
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
		return "CMD " + escapeJSON(cmd)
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
	case c.hasFile("next.config.js") || c.hasFile("next.config.mjs") || c.hasFile("next.config.ts") || pkg.hasDep("next"):
		return "Next.js", false
	case c.hasFile("nuxt.config.ts") || c.hasFile("nuxt.config.js") || pkg.hasDep("nuxt"):
		return "Nuxt", false
	case c.hasFile("angular.json") || pkg.hasDep("@angular/core") || strings.Contains(buildScript, "ng build"):
		return "Angular", true
	case c.hasFile("vite.config.ts") || c.hasFile("vite.config.js") || c.hasFile("vite.config.mjs") || pkg.hasDep("vite") || strings.Contains(buildScript, "vite build"):
		return "Vite", true
	case c.hasFile("astro.config.mjs") || c.hasFile("astro.config.ts") || c.hasFile("astro.config.js") || pkg.hasDep("astro") || strings.Contains(buildScript, "astro build"):
		return "Astro", true
	case c.hasFile("gatsby-config.js") || c.hasFile("gatsby-config.ts") || c.hasFile("gatsby-config.mjs") || pkg.hasDep("gatsby") || strings.Contains(buildScript, "gatsby build"):
		return "Gatsby", true
	case c.hasFile("vue.config.js") || c.hasFile("vue.config.ts") || pkg.hasDep("@vue/cli-service") || strings.Contains(buildScript, "vue-cli-service build"):
		return "Vue CLI", true
	case pkg.hasDep("react-scripts") || strings.Contains(buildScript, "react-scripts build"):
		return "Create React App", true
	case c.hasFile("svelte.config.js") || c.hasFile("svelte.config.mjs") || pkg.hasDep("@sveltejs/kit"):
		if pkg.hasDep("@sveltejs/adapter-static") {
			return "SvelteKit", true
		}
		return "SvelteKit", false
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

func (c *Context) hasNodeEntryFile() bool {
	for _, f := range []string{"server.js", "app.js", "index.js", "server.mjs", "app.mjs", "index.mjs", "server.cjs", "index.cjs", "src/index.js", "src/server.js", "src/main.js"} {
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

func pythonFramework(c *Context) string {
	if c.hasFile("manage.py") {
		return "Django"
	}
	hint := strings.ToLower(c.readText(32<<10, "main.py", "app.py", "src/main.py", "app/main.py", "backend/main.py", "api/main.py", "src/app.py", "wsgi.py", "asgi.py"))
	switch {
	case strings.Contains(hint, "fastapi("):
		return "FastAPI"
	case strings.Contains(hint, "flask("):
		return "Flask"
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
	return "node:" + versionOr(c.Version, "22") + "-bookworm-slim"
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

func nodeDefaultStart(c *Context, pm string, pkg packageJSON) (string, error) {
	if pkg.script("start") != "" {
		return nodeRunCmd(pm, "start"), nil
	}
	run := "node"
	if pm == "bun" {
		run = "bun"
	}
	if main := strings.TrimSpace(pkg.Main); main != "" {
		return run + " " + main, nil
	}
	for _, cand := range []string{"server.js", "app.js", "index.js", "server.mjs", "app.mjs", "index.mjs", "server.cjs", "src/index.js", "src/server.js", "src/main.js"} {
		if c.hasFile(cand) {
			return run + " " + cand, nil
		}
	}
	return "", errors.New("L0wkey buildpack: could not determine a start command for this Node.js app. Set a start command in Build & Runtime")
}

func nodeDockerfile(c *Context, port int, runtime string) (string, error) {
	pkg := readPackageJSON(c)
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
		startCmd, err = nodeDefaultStart(c, pm, pkg)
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
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

type pythonModule struct {
	Dir  string // "" for repository root
	Mod  string // module name without .py
	File string // relative file path
}

func findPythonModule(c *Context, needle string) (pythonModule, bool) {
	for _, rel := range []string{"main.py", "app.py", "src/main.py", "app/main.py", "backend/main.py", "api/main.py", "src/app.py", "wsgi.py", "asgi.py"} {
		if !c.hasFile(rel) {
			continue
		}
		content := c.readHint(rel, 32<<10)
		if needle != "" && !strings.Contains(content, needle) {
			continue
		}
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		return pythonModule{Dir: dir, Mod: strings.TrimSuffix(path.Base(rel), ".py"), File: rel}, true
	}
	return pythonModule{}, false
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
		return "RUN pip install --no-cache-dir pipenv && pipenv install --deploy --system"
	}
	return "RUN true"
}

func pythonStartCommand(c *Context, framework string, port int) (string, error) {
	if framework == "Django" && c.hasFile("manage.py") {
		return fmt.Sprintf("python manage.py runserver 0.0.0.0:%d --noreload", port), nil
	}
	if framework == "FastAPI" {
		if m, ok := findPythonModule(c, "FastAPI("); ok {
			cmd := fmt.Sprintf("uvicorn %s:app --host 0.0.0.0 --port %d", m.Mod, port)
			if m.Dir != "" {
				cmd += " --app-dir " + m.Dir
			}
			return cmd, nil
		}
	}
	if framework == "Flask" {
		if m, ok := findPythonModule(c, "Flask("); ok {
			appRef := m.Mod
			if m.Dir != "" {
				appRef = strings.ReplaceAll(m.Dir, "/", ".") + "." + m.Mod + ":app"
			}
			return fmt.Sprintf("flask --app %s run --host=0.0.0.0 --port=%d", appRef, port), nil
		}
	}
	for _, cand := range []string{"main.py", "app.py", "src/main.py", "app/main.py", "backend/main.py", "api/main.py"} {
		if c.hasFile(cand) {
			return "python " + cand, nil
		}
	}
	return "", errors.New("L0wkey buildpack: could not determine a start command for this Python app. Set a start command in Build & Runtime")
}

func pythonDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "3.12")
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
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM python:%s-slim AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libpq5 && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1\n")
	b.WriteString("ENV PATH=\"/opt/venv/bin:$PATH\" PYTHONPATH=/app\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString("WORKDIR /app\n")
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /opt/venv /opt/venv\n")
	b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func phpDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "8.4")
	laravel := c.hasFile("artisan")
	startCmd := c.StartCommand
	if startCmd == "" {
		switch {
		case laravel:
			startCmd = fmt.Sprintf("php artisan serve --host=0.0.0.0 --port=%d", port)
		case c.hasFile("public/index.php"):
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d -t public", port)
		default:
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d", port)
		}
	}
	composerInstall := "composer install --no-dev --no-interaction --prefer-dist --optimize-autoloader --no-scripts"
	if c.InstallCommand != "" {
		composerInstall = c.InstallCommand
	}
	hasComposer := c.hasFile("composer.json") || c.InstallCommand != ""

	var b strings.Builder
	// Optional frontend asset build for Laravel / PHP projects that ship a
	// package.json with a build script (Vite, Mix, etc.).
	pkg := readPackageJSON(c)
	hasAssets := c.hasFile("package.json") && (pkg.script("build") != "" || c.BuildCommand != "")
	if hasAssets {
		pm := nodePackageManager(c)
		assetImage := "node:22-bookworm-slim"
		if pm == "bun" {
			assetImage = "oven/bun:1-slim"
		}
		assetInstall := nodeInstallRun(c, pm, "")
		assetBuild := nodeDefaultBuild(c, pm, pkg, c.BuildCommand)
		if assetBuild == "" && pkg.script("build") != "" {
			assetBuild = nodeRunCmd(pm, "build")
		}
		b.WriteString("FROM " + assetImage + " AS assets\n")
		b.WriteString("WORKDIR /app\n")
		b.WriteString("ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0\n")
		b.WriteString("COPY . .\n")
		b.WriteString(assetInstall + "\n")
		if assetBuild != "" {
			b.WriteString("RUN " + assetBuild + "\n")
		}
		b.WriteString("\n")
	}

	if hasComposer {
		b.WriteString("FROM composer:2 AS vendor\n")
		b.WriteString("WORKDIR /app\n")
		b.WriteString("COPY . .\n")
		b.WriteString("RUN " + composerInstall + "\n")
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("FROM php:%s-cli AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libzip-dev libonig-dev libxml2-dev libicu-dev libpq-dev unzip && docker-php-ext-install pdo_mysql pdo_pgsql mbstring bcmath zip intl exif pcntl && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("ENV PORT=" + fmt.Sprint(port) + "\n")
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
		b.WriteString("COPY --from=vendor --chown=1000:1000 /app /app\n")
	} else {
		b.WriteString("COPY --chown=1000:1000 . /app\n")
	}
	if hasAssets {
		b.WriteString("COPY --from=assets --chown=1000:1000 /app/public /app/public\n")
	}
	if laravel {
		b.WriteString("RUN mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache && (php artisan package:discover --ansi || true) && chown -R 1000:1000 storage bootstrap/cache\n")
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

func goDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "1.23")
	build := c.BuildCommand
	if build == "" {
		build = fmt.Sprintf("CGO_ENABLED=0 GOOS=linux go build -ldflags=\"-s -w\" -o /out/app %s", goBuildTarget(c))
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM golang:%s-bookworm AS build\n", ver))
	b.WriteString("WORKDIR /src\n")
	b.WriteString("COPY . .\n")
	b.WriteString("RUN go mod download || true\n")
	b.WriteString("RUN " + build + "\n")
	b.WriteString("\nFROM debian:bookworm-slim AS runtime\n")
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /out/app /app/app\n")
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
	ver := versionOr(c.Version, "21")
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
	ver := versionOr(c.Version, "3.3")
	startCmd := c.StartCommand
	if startCmd == "" {
		switch {
		case c.hasFile("config/application.rb"):
			startCmd = fmt.Sprintf("bundle exec rails server -b 0.0.0.0 -p %d", port)
		case c.hasFile("app.rb"):
			startCmd = "bundle exec ruby app.rb"
		case c.hasFile("config.ru"):
			startCmd = fmt.Sprintf("bundle exec rackup -o 0.0.0.0 -p %d", port)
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
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func dotnetDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "8.0")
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
		b.WriteString("COPY --from=build --chown=1000:1000 /out /usr/share/nginx/html\n")
	} else {
		src := "."
		if publish != "" && (c.hasPrefix(publish+"/") || c.hasFile(publish)) {
			src = publish
		}
		b.WriteString("FROM nginxinc/nginx-unprivileged:1-alpine AS runtime\n")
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
