// Package buildpack detects application runtimes from repository files and
// generates multi-stage Dockerfiles (the "L0wkey buildpack") for repos that do
// not ship their own Dockerfile.
package buildpack

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	Runtime     string `json:"runtime"`
	Framework   string `json:"framework,omitempty"`
	BuildMethod string `json:"build_method"` // dockerfile | compose | buildpack
	Dockerfile  string `json:"dockerfile,omitempty"`
	ComposeFile string `json:"compose_file,omitempty"`
	Reason      string `json:"reason"`
}

var versionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

func (c *Context) hasFile(path string) bool {
	for _, f := range c.Files {
		if f == path {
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
	b, err := os.ReadFile(filepath.Join(c.Dir, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = b[:max]
	}
	return string(b)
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
	for _, cf := range []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"} {
		if c.ComposeFile != "" && c.ComposeFile != "docker-compose.yml" {
			if c.hasFile(c.ComposeFile) {
				return Detection{Runtime: "compose", BuildMethod: "compose", ComposeFile: c.ComposeFile, Reason: "found " + c.ComposeFile}
			}
			break
		}
		if c.hasFile(cf) {
			return Detection{Runtime: "compose", BuildMethod: "compose", ComposeFile: cf, Reason: "found " + cf}
		}
	}
	d := Detection{BuildMethod: "buildpack"}
	if c.RuntimeHint != "" && c.RuntimeHint != "auto" {
		d.Runtime = c.RuntimeHint
		d.Reason = "runtime selected manually"
		if d.Runtime == "node" && (c.hasFile("next.config.js") || c.hasFile("next.config.mjs") || c.hasFile("next.config.ts")) {
			d.Framework = "Next.js"
		}
		if d.Runtime == "node" && c.hasFile("nuxt.config.ts") {
			d.Framework = "Nuxt"
		}
		return d
	}
	switch {
	case c.hasFile("go.mod"):
		d.Runtime, d.Reason = "go", "found go.mod"
	case c.hasFile("Cargo.toml"):
		d.Runtime, d.Reason = "rust", "found Cargo.toml"
	case c.hasFile("package.json"):
		d.Runtime, d.Reason = "node", "found package.json"
		if c.hasFile("bun.lockb") || c.hasFile("bun.lock") {
			d.Runtime, d.Reason = "bun", "found bun lockfile"
		}
		if c.hasFile("next.config.js") || c.hasFile("next.config.mjs") || c.hasFile("next.config.ts") {
			d.Framework = "Next.js"
		} else if c.hasFile("nuxt.config.ts") || c.hasFile("nuxt.config.js") {
			d.Framework = "Nuxt"
		} else if c.hasFile("vite.config.ts") || c.hasFile("vite.config.js") {
			d.Framework = "Vite"
		}
	case c.hasFile("requirements.txt") || c.hasFile("pyproject.toml") || c.hasFile("Pipfile") || c.hasFile("manage.py"):
		d.Runtime, d.Reason = "python", "found Python project files"
		if c.hasFile("manage.py") {
			d.Framework = "Django"
		} else {
			hint := c.readHint("main.py", 8192) + c.readHint("app.py", 8192) + c.readHint("src/main.py", 8192)
			switch {
			case strings.Contains(hint, "FastAPI("):
				d.Framework = "FastAPI"
			case strings.Contains(hint, "Flask("):
				d.Framework = "Flask"
			}
		}
	case c.hasFile("artisan") || c.hasFile("composer.json"):
		d.Runtime, d.Reason = "php", "found composer.json / artisan"
		if c.hasFile("artisan") {
			d.Framework = "Laravel"
		} else if c.hasFile("bin/console") {
			d.Framework = "Symfony"
		}
	case c.hasFile("pom.xml") || c.hasFile("build.gradle") || c.hasFile("build.gradle.kts"):
		d.Runtime, d.Reason = "java", "found Maven/Gradle build file"
		if c.hasFile("pom.xml") {
			d.Framework = "Maven"
		} else {
			d.Framework = "Gradle"
		}
	case c.hasFile("Gemfile"):
		d.Runtime, d.Reason = "ruby", "found Gemfile"
		if c.hasFile("config/application.rb") {
			d.Framework = "Rails"
		}
	case c.hasSuffix(".csproj") || c.hasSuffix(".sln") || c.hasFile("Program.cs"):
		d.Runtime, d.Reason = "dotnet", "found .NET project files"
		d.Framework = "ASP.NET Core"
	case c.hasFile("index.html"):
		d.Runtime, d.Reason = "static", "found index.html"
	default:
		d.Runtime = "unknown"
		d.Reason = "no supported runtime files were detected"
	}
	return d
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

func extBlock(c *Context, stage string) string {
	var b strings.Builder
	for _, key := range c.ExtensionKeys {
		def, ok := c.ExtensionDefs[key]
		if !ok || strings.TrimSpace(def.Install) == "" {
			continue
		}
		switch stage {
		case "runtime":
			// Node-based extensions (pnpm/yarn/bun) and composer are installed in the respective stages.
			if key == "composer" && !strings.HasPrefix(c.RuntimeHint, "php") {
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
	}
	return b.String()
}

// packageJSON is the subset of package.json we inspect.
type packageJSON struct {
	Name           string            `json:"name"`
	Main           string            `json:"main"`
	Scripts        map[string]string `json:"scripts"`
	PackageManager string            `json:"packageManager"`
}

func readPackageJSON(c *Context) packageJSON {
	var p packageJSON
	_ = json.Unmarshal([]byte(c.readHint("package.json", 1<<20)), &p)
	return p
}

// GenerateDockerfile renders a Dockerfile for the detected buildpack runtime.
func GenerateDockerfile(c *Context) (string, error) {
	det := Detect(c)
	if det.Runtime == "unknown" || det.Runtime == "" {
		return "", errors.New("L0wkey buildpack: could not detect a supported runtime. Add a Dockerfile or choose a runtime manually")
	}
	c.RuntimeHint = det.Runtime
	port := c.Port
	if port <= 0 || port > 65535 {
		port = 3000
	}
	if !versionRe.MatchString(c.StartCommand) && len(c.StartCommand) > 2000 {
		return "", errors.New("start command is too long")
	}
	var df string
	var err error
	switch det.Runtime {
	case "node":
		df, err = nodeDockerfile(c, port, "node", "")
	case "bun":
		df, err = nodeDockerfile(c, port, "bun", "")
	case "python":
		df, err = pythonDockerfile(c, port)
	case "php":
		df, err = phpDockerfile(c, port)
	case "go":
		df, err = goDockerfile(c)
	case "rust":
		df, err = rustDockerfile(c)
	case "java":
		df, err = javaDockerfile(c)
	case "ruby":
		df, err = rubyDockerfile(c, port)
	case "dotnet":
		df, err = dotnetDockerfile(c, port)
	case "static":
		df, err = staticDockerfile(c, port)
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
	default:
		return "npm"
	}
}

func nodeDockerfile(c *Context, port int, runtime, _ string) (string, error) {
	pkg := readPackageJSON(c)
	pm := nodePackageManager(c)
	ver := versionOr(c.Version, "22")
	var b strings.Builder
	installCmd := c.InstallCommand
	buildCmd := c.BuildCommand
	startCmd := c.StartCommand

	baseImage := fmt.Sprintf("node:%s-bookworm-slim", ver)
	installStep := ""
	switch pm {
	case "pnpm":
		installStep = "RUN corepack enable && corepack prepare pnpm@latest --activate\nRUN pnpm install --frozen-lockfile || pnpm install"
		if installCmd != "" {
			installStep = "RUN corepack enable && " + installCmd
		}
		if buildCmd == "" && pkg.Scripts["build"] != "" {
			buildCmd = "pnpm run build"
		}
		if startCmd == "" {
			if pkg.Scripts["start"] != "" {
				startCmd = "pnpm run start"
			}
		}
	case "yarn":
		installStep = "RUN corepack enable\nRUN yarn install"
		if installCmd != "" {
			installStep = "RUN corepack enable && " + installCmd
		}
		if buildCmd == "" && pkg.Scripts["build"] != "" {
			buildCmd = "yarn run build"
		}
		if startCmd == "" && pkg.Scripts["start"] != "" {
			startCmd = "yarn run start"
		}
	case "bun":
		baseImage = "oven/bun:" + versionOr(c.Version, "1") + "-slim"
		installStep = "RUN bun install"
		if installCmd != "" {
			installStep = "RUN " + installCmd
		}
		if buildCmd == "" && pkg.Scripts["build"] != "" {
			buildCmd = "bun run build"
		}
		if startCmd == "" && pkg.Scripts["start"] != "" {
			startCmd = "bun run start"
		}
	default:
		installStep = "RUN npm install --no-audit --no-fund"
		if c.hasFile("package-lock.json") {
			installStep = "RUN npm ci --no-audit --no-fund"
		}
		if installCmd != "" {
			installStep = "RUN " + installCmd
		}
		if buildCmd == "" && pkg.Scripts["build"] != "" {
			buildCmd = "npm run build"
		}
		if startCmd == "" && pkg.Scripts["start"] != "" {
			startCmd = "npm run start"
		}
	}
	if runtime == "bun" && pm != "bun" {
		baseImage = "oven/bun:" + versionOr(c.Version, "1") + "-slim"
		installStep = "RUN bun install"
		if buildCmd == "" && pkg.Scripts["build"] != "" {
			buildCmd = "bun run build"
		}
		if startCmd == "" && pkg.Scripts["start"] != "" {
			startCmd = "bun run start"
		}
	}
	if startCmd == "" {
		switch {
		case pkg.Main != "":
			startCmd = "node " + pkg.Main
		case c.hasFile("server.js"):
			startCmd = "node server.js"
		case c.hasFile("app.js"):
			startCmd = "node app.js"
		case c.hasFile("index.js"):
			startCmd = "node index.js"
		default:
			return "", errors.New("L0wkey buildpack: could not determine a start command for this Node.js app. Set a start command in Build & Runtime")
		}
	}

	b.WriteString("FROM " + baseImage + " AS build\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("ENV NEXT_TELEMETRY_DISABLED=1\n")
	b.WriteString("COPY . .\n")
	b.WriteString(installStep + "\n")
	if buildCmd != "" {
		b.WriteString("RUN " + buildCmd + "\n")
	}
	// Built-in extensions needed during build (pnpm/yarn/bun) are handled via corepack/base image.
	b.WriteString("\nFROM " + baseImage + " AS runtime\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(fmt.Sprintf("ENV NODE_ENV=production PORT=%d\n", port))
	// Inject runtime extensions (skip package-manager extensions already present).
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build --chown=1000:1000 /app /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func pythonDockerfile(c *Context, port int) (string, error) {
	ver := versionOr(c.Version, "3.12")
	startCmd := c.StartCommand
	install := c.InstallCommand
	if install == "" {
		switch {
		case c.hasFile("requirements.txt"):
			install = "pip install --no-cache-dir -r requirements.txt"
		case c.hasFile("pyproject.toml"):
			install = "pip install --no-cache-dir ."
		default:
			install = "true"
		}
	}
	if startCmd == "" {
		appModule := ""
		if c.hasFile("main.py") {
			appModule = "main:app"
		} else if c.hasFile("app.py") {
			appModule = "app:app"
		} else if c.hasFile("src/main.py") {
			appModule = "main:app"
		}
		hint := c.readHint("main.py", 8192) + c.readHint("app.py", 8192) + c.readHint("src/main.py", 8192)
		switch {
		case strings.Contains(hint, "FastAPI(") && appModule != "":
			startCmd = fmt.Sprintf("uvicorn %s --host 0.0.0.0 --port %d", appModule, port)
		case strings.Contains(hint, "Flask("):
			mod := "main"
			if c.hasFile("app.py") && !c.hasFile("main.py") {
				mod = "app"
			}
			startCmd = fmt.Sprintf("flask --app %s run --host 0.0.0.0 --port %d", mod, port)
		case c.hasFile("manage.py"):
			startCmd = fmt.Sprintf("python manage.py runserver 0.0.0.0:%d", port)
		case c.hasFile("main.py"):
			startCmd = "python main.py"
		case c.hasFile("app.py"):
			startCmd = "python app.py"
		case c.hasFile("src/main.py"):
			startCmd = "python src/main.py"
		default:
			return "", errors.New("L0wkey buildpack: could not determine a start command for this Python app. Set a start command in Build & Runtime")
		}
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM python:%s-slim AS build\n", ver))
	b.WriteString("ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("RUN python -m venv /opt/venv\n")
	b.WriteString("ENV PATH=\"/opt/venv/bin:$PATH\"\n")
	b.WriteString("COPY . .\n")
	b.WriteString("RUN " + install + "\n")
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM python:%s-slim AS runtime\n", ver))
	b.WriteString("ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PATH=\"/opt/venv/bin:$PATH\"\n")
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
	ver := versionOr(c.Version, "8.3")
	laravel := c.hasFile("artisan")
	startCmd := c.StartCommand
	if startCmd == "" {
		if laravel {
			startCmd = fmt.Sprintf("php artisan serve --host=0.0.0.0 --port=%d", port)
		} else if c.hasFile("public/index.php") {
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d -t public", port)
		} else {
			startCmd = fmt.Sprintf("php -S 0.0.0.0:%d", port)
		}
	}
	var b strings.Builder
	b.WriteString("FROM composer:2 AS vendor\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString("COPY . .\n")
	composerInstall := "composer install --no-dev --no-interaction --prefer-dist --optimize-autoloader --no-scripts"
	if laravel {
		composerInstall = "composer install --no-dev --no-interaction --prefer-dist --optimize-autoloader"
	}
	if c.InstallCommand != "" {
		composerInstall = c.InstallCommand
	}
	b.WriteString("RUN " + composerInstall + "\n")
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("FROM php:%s-cli AS runtime\n", ver))
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends libzip-dev libonig-dev libxml2-dev libicu-dev libpq-dev unzip && docker-php-ext-install pdo pdo_mysql pdo_pgsql mbstring bcmath zip intl && rm -rf /var/lib/apt/lists/*\n")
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
	b.WriteString("COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer\n")
	b.WriteString("COPY --from=vendor --chown=1000:1000 /app /app\n")
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	b.WriteString(cmdLine(startCmd) + "\n")
	return b.String(), nil
}

func goDockerfile(c *Context) (string, error) {
	ver := versionOr(c.Version, "1.23")
	build := c.BuildCommand
	if build == "" {
		build = "CGO_ENABLED=0 GOOS=linux go build -ldflags=\"-s -w\" -o /out/app ."
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("FROM golang:%s-bookworm AS build\n", ver))
	b.WriteString("WORKDIR /src\n")
	b.WriteString("COPY . .\n")
	b.WriteString("RUN go mod download\n")
	b.WriteString("RUN " + build + "\n")
	b.WriteString("\nFROM debian:bookworm-slim AS runtime\n")
	b.WriteString("RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*\n")
	b.WriteString("WORKDIR /app\n")
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /out/app /app/app\n")
	b.WriteString("EXPOSE " + fmt.Sprint(c.Port) + "\n")
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"/app/app\"]\n")
	}
	return b.String(), nil
}

var cargoNameRe = regexp.MustCompile(`(?m)^\s*name\s*=\s*"([A-Za-z0-9_-]+)"`)

func rustDockerfile(c *Context) (string, error) {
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
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString(fmt.Sprintf("COPY --from=build /src/target/release/%s /app/app\n", bin))
	b.WriteString("EXPOSE " + fmt.Sprint(c.Port) + "\n")
	if c.StartCommand != "" {
		b.WriteString(cmdLine(c.StartCommand) + "\n")
	} else {
		b.WriteString("CMD [\"/app/app\"]\n")
	}
	return b.String(), nil
}

func javaDockerfile(c *Context) (string, error) {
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
		b.WriteString("RUN mkdir -p /out && cp \"$(find target -maxdepth 1 -name '*.jar' ! -name '*-plain.jar' ! -name '*-sources.jar' | head -n1)\" /out/app.jar\n")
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
	b.WriteString(extBlock(c, "runtime"))
	b.WriteString("COPY --from=build /out/app.jar /app/app.jar\n")
	b.WriteString("EXPOSE " + fmt.Sprint(c.Port) + "\n")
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
		build = "dotnet restore && dotnet publish -c Release -o /out --no-restore"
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

func staticDockerfile(c *Context, port int) (string, error) {
	publish := c.PublishDirectory
	if publish == "" {
		for _, cand := range []string{"dist", "build", "out"} {
			if c.hasFile(cand+"/index.html") || c.hasPrefix(cand+"/") {
				publish = cand
				break
			}
		}
	}
	var b strings.Builder
	b.WriteString("FROM node:22-bookworm-slim AS build\n")
	b.WriteString("WORKDIR /app\nCOPY . .\n")
	if c.BuildCommand != "" {
		b.WriteString("RUN " + c.BuildCommand + "\n")
	} else if c.hasFile("package.json") {
		b.WriteString("RUN npm install --no-audit --no-fund && npm run build\n")
	}
	b.WriteString("\nFROM nginxinc/nginx-unprivileged:1-alpine AS runtime\n")
	if publish != "" {
		b.WriteString(fmt.Sprintf("COPY --from=build --chown=1000:1000 /app/%s /usr/share/nginx/html\n", strings.Trim(publish, "/")))
	} else {
		b.WriteString("COPY --chown=1000:1000 . /usr/share/nginx/html\n")
	}
	b.WriteString("RUN mkdir -p /etc/nginx/templates && printf 'server {\\n  listen ${PORT};\\n  root /usr/share/nginx/html;\\n  index index.html;\\n  location / {\\n    try_files $uri $uri/ /index.html;\\n  }\\n}\\n' > /etc/nginx/templates/default.conf.template && rm -f /etc/nginx/conf.d/default.conf\n")
	b.WriteString(fmt.Sprintf("ENV PORT=%d\n", port))
	b.WriteString(fmt.Sprintf("EXPOSE %d\n", port))
	return b.String(), nil
}
