package server

// RuntimeInfo describes a supported application runtime.
type RuntimeInfo struct {
	Key            string   `json:"key"`
	Label          string   `json:"label"`
	DefaultVersion string   `json:"default_version"`
	Versions       []string `json:"versions"`
	DetectionFiles []string `json:"detection_files"`
}

// RuntimeCatalog lists runtimes supported by the generated buildpacks.
var RuntimeCatalog = []RuntimeInfo{
	{Key: "node", Label: "Node.js / JavaScript / TypeScript (Next.js, Nuxt, NestJS, Express…)", DefaultVersion: "22", Versions: []string{"22", "20", "18"}, DetectionFiles: []string{"package.json", "next.config.js", "nuxt.config.ts"}},
	{Key: "bun", Label: "Bun", DefaultVersion: "1", Versions: []string{"1"}, DetectionFiles: []string{"bun.lockb", "bun.lock"}},
	{Key: "python", Label: "Python (FastAPI, Flask, Django…)", DefaultVersion: "3.12", Versions: []string{"3.12", "3.11", "3.10"}, DetectionFiles: []string{"requirements.txt", "pyproject.toml", "Pipfile", "manage.py"}},
	{Key: "php", Label: "PHP (Laravel, Symfony…)", DefaultVersion: "8.4", Versions: []string{"8.4", "8.5", "8.3", "8.2"}, DetectionFiles: []string{"composer.json", "artisan", "index.php"}},
	{Key: "go", Label: "Go (APIs, web apps, bots.)", DefaultVersion: "1.26", Versions: []string{"1.27", "1.26", "1.25", "1.24", "1.23", "1.22"}, DetectionFiles: []string{"go.mod"}},
	{Key: "rust", Label: "Rust", DefaultVersion: "1", Versions: []string{"1"}, DetectionFiles: []string{"Cargo.toml"}},
	{Key: "java", Label: "Java (Maven / Gradle)", DefaultVersion: "21", Versions: []string{"21", "17"}, DetectionFiles: []string{"pom.xml", "build.gradle", "build.gradle.kts"}},
	{Key: "ruby", Label: "Ruby", DefaultVersion: "3.3", Versions: []string{"3.3", "3.2"}, DetectionFiles: []string{"Gemfile", "config/application.rb"}},
	{Key: "dotnet", Label: "ASP.NET Core (.NET)", DefaultVersion: "8.0", Versions: []string{"8.0", "9.0"}, DetectionFiles: []string{"*.csproj", "*.sln"}},
	{Key: "static", Label: "Static site / frontend (Vite, React, Vue, Angular, Astro, HTML)", DefaultVersion: "", Versions: []string{}, DetectionFiles: []string{"index.html", "vite.config.ts", "react-scripts", "astro.config.mjs", "angular.json"}},
}

// IsValidRuntime reports whether a runtime key exists in the catalog.
func IsValidRuntime(key string) bool {
	for _, r := range RuntimeCatalog {
		if r.Key == key {
			return true
		}
	}
	return false
}

// ExtensionInfo describes an optional runtime extension.
type ExtensionInfo struct {
	Key            string            `json:"key"`
	Name           string            `json:"name"`
	Category       string            `json:"category"`
	Description    string            `json:"description"`
	PerApp         bool              `json:"per_app"`
	NodeInstall    bool              `json:"node_install"`
	NodePackages   []string          `json:"node_packages,omitempty"`
	RuntimeInstall string            `json:"-"`               // Dockerfile lines injected into generated images
	RuntimeEnv     map[string]string `json:"env,omitempty"`   // env vars baked into the runtime image
	Tools          []string          `json:"tools,omitempty"` // executable names provided by the extension
	Paths          []string          `json:"paths,omitempty"` // absolute executable paths in the container / on the node
	Note           string            `json:"note,omitempty"`
}

const debianApt = "RUN apt-get update && apt-get install -y --no-install-recommends "

// ExtensionCatalog lists runtime extensions that can be injected into generated
// application images and/or installed on worker nodes from an allow-list.
var ExtensionCatalog = []ExtensionInfo{
	{Key: "ffmpeg", Name: "FFmpeg + FFprobe", Category: "media", Description: "Audio/video processing and probing.", PerApp: true, NodeInstall: true, NodePackages: []string{"ffmpeg"}, Tools: []string{"ffmpeg", "ffprobe"}, Paths: []string{"/usr/bin/ffmpeg", "/usr/bin/ffprobe"}, RuntimeInstall: debianApt + "ffmpeg && rm -rf /var/lib/apt/lists/*"},
	{Key: "imagemagick", Name: "ImageMagick", Category: "media", Description: "Image conversion and manipulation.", PerApp: true, NodeInstall: true, NodePackages: []string{"imagemagick"}, Tools: []string{"magick", "convert"}, Paths: []string{"/usr/bin/magick", "/usr/bin/convert"}, RuntimeInstall: debianApt + "imagemagick && rm -rf /var/lib/apt/lists/*"},
	{Key: "graphicsmagick", Name: "GraphicsMagick", Category: "media", Description: "Fast image processing toolkit (gm).", PerApp: true, NodeInstall: true, NodePackages: []string{"graphicsmagick"}, Tools: []string{"gm"}, Paths: []string{"/usr/bin/gm"}, RuntimeInstall: debianApt + "graphicsmagick && rm -rf /var/lib/apt/lists/*"},
	{Key: "webp", Name: "WebP tools", Category: "media", Description: "cwebp/dwebp encoding tools. Sharp itself is an npm dependency, not an extension.", PerApp: true, NodeInstall: true, NodePackages: []string{"webp"}, Tools: []string{"cwebp"}, Paths: []string{"/usr/bin/cwebp", "/usr/bin/dwebp"}, RuntimeInstall: debianApt + "webp && rm -rf /var/lib/apt/lists/*"},
	{Key: "avif", Name: "AVIF tools", Category: "media", Description: "AVIF encoding tools via libavif.", PerApp: true, NodeInstall: true, NodePackages: []string{"libavif-bin"}, Tools: []string{"avifenc"}, Paths: []string{"/usr/bin/avifenc", "/usr/bin/avifdec"}, RuntimeInstall: debianApt + "libavif-bin && rm -rf /var/lib/apt/lists/*"},
	{Key: "chromium", Name: "Chromium (headless)", Category: "browser", Description: "Chromium browser for Puppeteer / Playwright / Chrome-compatible automation.", PerApp: true, NodeInstall: false, Tools: []string{"chromium", "chromium-browser"}, Paths: []string{"/usr/bin/chromium"}, RuntimeInstall: debianApt + "chromium fonts-liberation fonts-noto-color-emoji ca-certificates && rm -rf /var/lib/apt/lists/*", RuntimeEnv: map[string]string{"CHROME_BIN": "/usr/bin/chromium", "PUPPETEER_EXECUTABLE_PATH": "/usr/bin/chromium"}, Note: "Injected into generated Debian-based runtime images. Browser automation containers should stay non-root with memory limits (default)."},
	{Key: "puppeteer", Name: "Puppeteer browser set", Category: "browser", Description: "Chromium plus system fonts configured for Puppeteer (PUPPETEER_EXECUTABLE_PATH).", PerApp: true, NodeInstall: false, Tools: []string{"chromium", "chromium-browser"}, Paths: []string{"/usr/bin/chromium"}, RuntimeInstall: debianApt + "chromium fonts-liberation fonts-noto-color-emoji ca-certificates && rm -rf /var/lib/apt/lists/*", RuntimeEnv: map[string]string{"PUPPETEER_EXECUTABLE_PATH": "/usr/bin/chromium", "PUPPETEER_SKIP_DOWNLOAD": "true"}, Note: "Requires the puppeteer npm package in your application."},
	{Key: "playwright", Name: "Playwright system libraries", Category: "browser", Description: "Shared libraries required by Playwright browsers on Debian-based images.", PerApp: true, NodeInstall: false, RuntimeInstall: debianApt + "libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libcups2 libdrm2 libxkbcommon0 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libasound2 libpango-1.0-0 libcairo2 && rm -rf /var/lib/apt/lists/*", Note: "Run 'npx playwright install chromium' in your install/build command to download the browsers."},
	{Key: "firefox", Name: "Firefox ESR", Category: "browser", Description: "Firefox ESR for headless automation on Debian-based images.", PerApp: true, NodeInstall: false, Tools: []string{"firefox-esr"}, Paths: []string{"/usr/bin/firefox-esr"}, RuntimeInstall: debianApt + "firefox-esr && rm -rf /var/lib/apt/lists/*"},
	{Key: "git", Name: "Git", Category: "devtools", Description: "Git client inside the runtime image or on the node.", PerApp: true, NodeInstall: true, NodePackages: []string{"git"}, Tools: []string{"git"}, Paths: []string{"/usr/bin/git"}, RuntimeInstall: debianApt + "git && rm -rf /var/lib/apt/lists/*"},
	{Key: "openssh-client", Name: "SSH client", Category: "devtools", Description: "OpenSSH client (ssh, scp, sftp).", PerApp: true, NodeInstall: true, NodePackages: []string{"openssh-client"}, Tools: []string{"ssh"}, Paths: []string{"/usr/bin/ssh", "/usr/bin/scp"}, RuntimeInstall: debianApt + "openssh-client && rm -rf /var/lib/apt/lists/*"},
	{Key: "composer", Name: "Composer", Category: "devtools", Description: "PHP dependency manager.", PerApp: true, NodeInstall: true, NodePackages: []string{"composer"}, Tools: []string{"composer"}, Paths: []string{"/usr/local/bin/composer"}, RuntimeInstall: "COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer"},
	{Key: "pip", Name: "pip", Category: "devtools", Description: "Python package installer.", PerApp: true, NodeInstall: true, NodePackages: []string{"python3-pip"}, Tools: []string{"pip3", "pip"}, Paths: []string{"/usr/bin/pip3", "/usr/bin/pip"}, RuntimeInstall: debianApt + "python3-pip python3-venv && rm -rf /var/lib/apt/lists/*"},
	{Key: "uv", Name: "uv", Category: "devtools", Description: "Extremely fast Python package manager.", PerApp: true, NodeInstall: false, Tools: []string{"uv"}, Paths: []string{"/usr/local/bin/uv", "/usr/local/bin/uvx"}, RuntimeInstall: "COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /usr/local/bin/"},
	{Key: "pnpm", Name: "pnpm", Category: "devtools", Description: "Fast, disk-efficient package manager for Node.js.", PerApp: true, NodeInstall: false, Tools: []string{"pnpm"}, Paths: []string{"/usr/local/bin/pnpm"}, RuntimeInstall: "RUN corepack enable && corepack prepare pnpm@latest --activate"},
	{Key: "yarn", Name: "Yarn", Category: "devtools", Description: "Package manager for Node.js (via corepack).", PerApp: true, NodeInstall: false, Tools: []string{"yarn"}, Paths: []string{"/usr/local/bin/yarn"}, RuntimeInstall: "RUN corepack enable"},
	{Key: "bun", Name: "Bun", Category: "devtools", Description: "All-in-one JavaScript runtime and package manager.", PerApp: true, NodeInstall: false, Tools: []string{"bun"}, Paths: []string{"/usr/local/bin/bun"}, RuntimeInstall: "COPY --from=oven/bun:1 /usr/local/bin/bun /usr/local/bin/bun"},
	{Key: "archives", Name: "Archive utilities", Category: "devtools", Description: "zip, unzip and tar.", PerApp: true, NodeInstall: true, NodePackages: []string{"zip", "unzip", "tar"}, Tools: []string{"unzip", "zip"}, Paths: []string{"/usr/bin/zip", "/usr/bin/unzip", "/usr/bin/tar"}, RuntimeInstall: debianApt + "zip unzip tar && rm -rf /var/lib/apt/lists/*"},
}

// ExtensionByKey looks up an extension descriptor.
func ExtensionByKey(key string) (*ExtensionInfo, bool) {
	for i := range ExtensionCatalog {
		if ExtensionCatalog[i].Key == key {
			return &ExtensionCatalog[i], true
		}
	}
	return nil, false
}

// TemplateInfo describes a one-click application template.
type TemplateInfo struct {
	Key             string            `json:"key"`
	Name            string            `json:"name"`
	Description     string            `json:"description"`
	Category        string            `json:"category"`
	Icon            string            `json:"icon"`
	SourceType      string            `json:"source_type"`
	BuildMethod     string            `json:"build_method"`
	RepoURL         string            `json:"repo_url,omitempty"`
	RepoBranch      string            `json:"repo_branch,omitempty"`
	BaseDirectory   string            `json:"base_directory,omitempty"`
	DockerImage     string            `json:"docker_image,omitempty"`
	DockerTag       string            `json:"docker_tag,omitempty"`
	Port            int               `json:"port"`
	Runtime         string            `json:"runtime,omitempty"`
	RuntimeVersion  string            `json:"runtime_version,omitempty"`
	StartCommand    string            `json:"start_command,omitempty"`
	HealthCheckPath string            `json:"health_check_path"`
	DefaultEnv      map[string]string `json:"default_env,omitempty"`
	SecretEnv       []string          `json:"secret_env,omitempty"` // env vars generated with a random secret on deploy
	Homepage        string            `json:"homepage,omitempty"`
	VolumeMount     string            `json:"volume_mount,omitempty"`
	Tags            []string          `json:"tags"`
}

// TemplateCatalog contains built-in templates that can be deployed in one click.
var TemplateCatalog = []TemplateInfo{
	{Key: "n8n", Name: "n8n", Description: "Workflow automation with 400+ integrations and AI nodes.", Category: "Automation", Icon: "Workflow", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/n8nio/n8n", DockerTag: "latest", Port: 5678, HealthCheckPath: "/healthz", VolumeMount: "/home/node/.n8n", DefaultEnv: map[string]string{"N8N_HOST": "0.0.0.0", "N8N_PORT": "5678", "N8N_PROTOCOL": "http", "N8N_SECURE_COOKIE": "false", "GENERIC_TIMEZONE": "UTC"}, Tags: []string{"automation", "workflow"}},
	{Key: "uptime-kuma", Name: "Uptime Kuma", Description: "Self-hosted monitoring tool with beautiful status pages.", Category: "Monitoring", Icon: "Activity", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/louislam/uptime-kuma", DockerTag: "1", Port: 3001, HealthCheckPath: "/", VolumeMount: "/app/data", Tags: []string{"monitoring", "uptime"}},
	{Key: "grafana", Name: "Grafana", Description: "Dashboards and observability for metrics and logs.", Category: "Monitoring", Icon: "ChartLine", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/grafana/grafana", DockerTag: "latest", Port: 3000, HealthCheckPath: "/api/health", VolumeMount: "/var/lib/grafana", Tags: []string{"monitoring", "dashboards"}},
	{Key: "vaultwarden", Name: "Vaultwarden", Description: "Lightweight, Bitwarden-compatible password manager server.", Category: "Productivity", Icon: "KeyRound", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/vaultwarden/server", DockerTag: "latest", Port: 80, HealthCheckPath: "/alive", VolumeMount: "/data", Tags: []string{"passwords", "security"}},
	{Key: "gitea", Name: "Gitea", Description: "Painless self-hosted Git service.", Category: "Developer Tools", Icon: "GitBranch", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/gitea/gitea", DockerTag: "1", Port: 3000, HealthCheckPath: "/api/healthz", VolumeMount: "/data", DefaultEnv: map[string]string{"GITEA__server__ROOT_URL": "http://localhost:3000/"}, Tags: []string{"git", "devtools"}},
	{Key: "ghost", Name: "Ghost", Description: "Professional publishing platform for blogs and newsletters.", Category: "CMS", Icon: "Newspaper", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/ghost", DockerTag: "5-alpine", Port: 2368, HealthCheckPath: "/", VolumeMount: "/var/lib/ghost/content", DefaultEnv: map[string]string{"url": "http://localhost:2368"}, Tags: []string{"blog", "cms"}},
	{Key: "metabase", Name: "Metabase", Description: "Open-source business intelligence and analytics.", Category: "Analytics", Icon: "BarChart3", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/metabase/metabase", DockerTag: "latest", Port: 3000, HealthCheckPath: "/api/health", VolumeMount: "/metabase-data", DefaultEnv: map[string]string{"MB_DB_FILE": "/metabase-data/metabase.db"}, Tags: []string{"analytics", "bi"}},
	{Key: "drawio", Name: "draw.io", Description: "Diagramming and whiteboarding for teams.", Category: "Productivity", Icon: "PenTool", SourceType: "image", BuildMethod: "image", DockerImage: "docker.io/jgraph/drawio", DockerTag: "latest", Port: 8080, HealthCheckPath: "/", Tags: []string{"diagrams", "whiteboard"}},
	{Key: "lavalink", Name: "Lavalink", Description: "Standalone audio sending node for Discord music bots (Lavalink v4 / Lavaplayer). One-click deploy with an auto-generated password and ready-to-copy connection details.", Category: "Bots", Icon: "Music", Homepage: "https://github.com/lavalink-devs/Lavalink", SourceType: "image", BuildMethod: "image", DockerImage: "ghcr.io/lavalink-devs/lavalink", DockerTag: "4", Port: 2333, HealthCheckPath: "/version", DefaultEnv: map[string]string{"SERVER_PORT": "2333", "JAVA_TOOL_OPTIONS": "-Xmx256m"}, SecretEnv: []string{"LAVALINK_SERVER_PASSWORD"}, Tags: []string{"lavalink", "discord", "music", "audio", "bot", "java"}},
	{Key: "nextjs-hello", Name: "Next.js (Hello World)", Description: "Official Next.js hello-world example built with the Node buildpack.", Category: "Starter", Icon: "Layers", SourceType: "git", BuildMethod: "buildpack", RepoURL: "https://github.com/vercel/next.js", RepoBranch: "canary", BaseDirectory: "examples/hello-world", Port: 3000, Runtime: "node", RuntimeVersion: "22", HealthCheckPath: "/", Tags: []string{"node", "nextjs", "starter"}},
	{Key: "flask-tutorial", Name: "Flask (Tutorial App)", Description: "Official Flask tutorial application built with the Python buildpack.", Category: "Starter", Icon: "FlaskConical", SourceType: "git", BuildMethod: "buildpack", RepoURL: "https://github.com/pallets/flask", RepoBranch: "main", BaseDirectory: "examples/tutorial", Port: 5000, Runtime: "python", RuntimeVersion: "3.12", StartCommand: "flask --app flaskr run --host=0.0.0.0 --port=5000", HealthCheckPath: "/", Tags: []string{"python", "flask", "starter"}},
}

// BuildMethods lists supported build methods with descriptions.
var BuildMethods = []map[string]string{
	{"key": "auto", "label": "Auto-detect", "description": "Detect Dockerfile, Compose or runtime files in the repository."},
	{"key": "dockerfile", "label": "Dockerfile", "description": "Build with BuildKit using a Dockerfile from the source."},
	{"key": "buildpack", "label": "L0wkey buildpack", "description": "Generate a multi-stage Dockerfile for the detected runtime."},
	{"key": "compose", "label": "Docker Compose", "description": "Deploy with docker compose from the repository."},
	{"key": "railpack", "label": "Railpack", "description": "Use Railpack when it is installed on the node."},
	{"key": "nixpacks", "label": "Nixpacks", "description": "Use Nixpacks when it is installed on the node."},
	{"key": "image", "label": "Prebuilt image", "description": "Pull and run an existing container image."},
}
