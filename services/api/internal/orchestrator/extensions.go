package orchestrator

import (
	"strings"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

// extensionDefsResult is the agent-side definition of a runtime extension.
type extensionDefinition struct {
	Install string
	Env     map[string]string
}

// extensionDefinitions mirrors the runtime-install portion of the extension
// catalog in the HTTP server package. It is kept here so the orchestrator can
// render extension definitions without importing the server package.
var extensionDefinitions = map[string]extensionDefinition{
	"ffmpeg":         {Install: "RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg && rm -rf /var/lib/apt/lists/*"},
	"imagemagick":    {Install: "RUN apt-get update && apt-get install -y --no-install-recommends imagemagick && rm -rf /var/lib/apt/lists/*"},
	"graphicsmagick": {Install: "RUN apt-get update && apt-get install -y --no-install-recommends graphicsmagick && rm -rf /var/lib/apt/lists/*"},
	"webp":           {Install: "RUN apt-get update && apt-get install -y --no-install-recommends webp && rm -rf /var/lib/apt/lists/*"},
	"avif":           {Install: "RUN apt-get update && apt-get install -y --no-install-recommends libavif-bin && rm -rf /var/lib/apt/lists/*"},
	"chromium":       {Install: "RUN apt-get update && apt-get install -y --no-install-recommends chromium fonts-liberation fonts-noto-color-emoji ca-certificates && rm -rf /var/lib/apt/lists/*", Env: map[string]string{"CHROME_BIN": "/usr/bin/chromium", "PUPPETEER_EXECUTABLE_PATH": "/usr/bin/chromium"}},
	"puppeteer":      {Install: "RUN apt-get update && apt-get install -y --no-install-recommends chromium fonts-liberation fonts-noto-color-emoji ca-certificates && rm -rf /var/lib/apt/lists/*", Env: map[string]string{"PUPPETEER_EXECUTABLE_PATH": "/usr/bin/chromium", "PUPPETEER_SKIP_DOWNLOAD": "true"}},
	"playwright":     {Install: "RUN apt-get update && apt-get install -y --no-install-recommends libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libcups2 libdrm2 libxkbcommon0 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libasound2 libpango-1.0-0 libcairo2 && rm -rf /var/lib/apt/lists/*"},
	"firefox":        {Install: "RUN apt-get update && apt-get install -y --no-install-recommends firefox-esr && rm -rf /var/lib/apt/lists/*"},
	"git":            {Install: "RUN apt-get update && apt-get install -y --no-install-recommends git && rm -rf /var/lib/apt/lists/*"},
	"openssh-client": {Install: "RUN apt-get update && apt-get install -y --no-install-recommends openssh-client && rm -rf /var/lib/apt/lists/*"},
	"composer":       {Install: "COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer"},
	"pip":            {Install: "RUN apt-get update && apt-get install -y --no-install-recommends python3-pip python3-venv && rm -rf /var/lib/apt/lists/*"},
	"uv":             {Install: "COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /usr/local/bin/"},
	"pnpm":           {Install: "RUN corepack enable && corepack prepare pnpm@latest --activate"},
	"yarn":           {Install: "RUN corepack enable"},
	"bun":            {Install: "COPY --from=oven/bun:1 /usr/local/bin/bun /usr/local/bin/bun"},
	"archives":       {Install: "RUN apt-get update && apt-get install -y --no-install-recommends zip unzip tar && rm -rf /var/lib/apt/lists/*"},
}

func extensionDefs(keys []string) map[string]protocol.ExtensionDef {
	out := map[string]protocol.ExtensionDef{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if def, ok := extensionDefinitions[k]; ok {
			out[k] = protocol.ExtensionDef{Install: def.Install, Env: def.Env}
		}
	}
	return out
}
