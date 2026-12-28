#!/usr/bin/env python3
"""L0wkey buildpack runtime matrix.

Deploys small sample applications for every runtime/framework supported by the
L0wkey buildpack through the real control-plane API and a connected worker node,
then verifies that each application ends up running and actually serves HTTP on
its default access URL.

Usage (against a panel):
    LOWKEY_URL=https://panel.example.com LOWKEY_API_TOKEN=lk_... \
        python3 scripts/dev/runtime_matrix.py [--only name1,name2] [--skip name]

Environment:
    LOWKEY_URL          Panel base URL (default http://127.0.0.1)
    LOWKEY_API_TOKEN    Admin API token (preferred), or LOWKEY_EMAIL/LOWKEY_PASSWORD
    LOWKEY_EMAIL        Admin e-mail for session login
    LOWKEY_PASSWORD     Admin password for session login
    MATRIX_PROJECT      Project name (default "Runtime Matrix")

Notes:
    Source-only stdlib; runs on Windows, Linux and WSL. The panel needs a
    connected worker node with Docker. Sample apps listen on 0.0.0.0 using the
    PORT environment variable set by the buildpack.
"""
import argparse
import http.cookiejar
import io
import json
import os
import sys
import time
import urllib.error
import urllib.request
import uuid
import zipfile

DEFAULT_CASE_TIMEOUT = 1800


class ApiError(Exception):
    def __init__(self, status, payload):
        self.status = status
        self.payload = payload
        super().__init__("HTTP %s: %s" % (status, str(payload)[:600]))


class Panel:
    def __init__(self, base_url, token="", email="", password=""):
        self.base = base_url.rstrip("/") + "/api/v1"
        self.token = token.strip()
        self.email = email
        self.password = password
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))
        self.csrf_token = ""

    def _csrf(self):
        if self.csrf_token:
            return self.csrf_token
        for c in self.jar:
            if c.name == "lk_csrf":
                return c.value
        return ""

    def raw(self, method, path, data=None, headers=None, timeout=180):
        url = path if path.startswith("http") else self.base + path
        hdrs = dict(headers or {})
        if self.token:
            hdrs["Authorization"] = "Bearer " + self.token
        elif self._csrf() and method not in ("GET", "HEAD"):
            hdrs.setdefault("X-CSRF-Token", self._csrf())
        req = urllib.request.Request(url, data=data, method=method, headers=hdrs)
        try:
            with self.opener.open(req, timeout=timeout) as resp:
                return resp.status, resp.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()

    def call(self, method, path, body=None, headers=None, timeout=180):
        data = None
        hdrs = dict(headers or {})
        if body is not None:
            data = json.dumps(body).encode()
            hdrs.setdefault("Content-Type", "application/json")
        status, raw = self.raw(method, path, data=data, headers=hdrs, timeout=timeout)
        try:
            payload = json.loads(raw.decode()) if raw else None
        except Exception:
            payload = raw.decode(errors="replace")
        if status >= 400:
            raise ApiError(status, payload)
        return payload

    def login(self):
        if self.token:
            me = self.call("GET", "/auth/me")
            return me.get("admin", {})
        res = self.call("POST", "/auth/login", {"email": self.email, "password": self.password})
        self.csrf_token = res.get("csrf_token", "")
        me = self.call("GET", "/auth/me")
        return me.get("admin", {})


def make_zip(files, wrap="", markers=None):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        # markers are zero-byte folder entries without a trailing slash, the way
        # some zip tools store directories (e.g. "_next/data" followed by files
        # inside it).
        for marker in markers or []:
            arc = (wrap.rstrip("/") + "/" + marker) if wrap else marker
            z.writestr(arc, b"")
        for name, content in sorted(files.items()):
            if isinstance(content, str):
                content = content.encode()
            arc = (wrap.rstrip("/") + "/" + name) if wrap else name
            z.writestr(arc, content)
    return buf.getvalue()


def upload_source(panel, app_id, zip_bytes, deploy=True):
    boundary = "----lowkey-matrix-" + uuid.uuid4().hex
    head = (
        "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"source.zip\"\r\n"
        "Content-Type: application/zip\r\n\r\n" % boundary
    ).encode()
    tail = ("\r\n--%s--\r\n" % boundary).encode()
    body = head + zip_bytes + tail
    status, raw = panel.raw(
        "POST", "/applications/%s/source%s" % (app_id, "?deploy=true" if deploy else ""),
        data=body, headers={"Content-Type": "multipart/form-data; boundary=" + boundary},
        timeout=300,
    )
    try:
        payload = json.loads(raw.decode()) if raw else None
    except Exception:
        payload = raw.decode(errors="replace")
    if status >= 400:
        raise ApiError(status, payload)
    return payload


def logs_text(dep):
    logs = dep.get("logs")
    if logs is None:
        return ""
    if isinstance(logs, list):
        return "\n".join(str(x) for x in logs)
    return str(logs)


def tail_text(text, max_chars=5000):
    text = (text or "").strip()
    if len(text) <= max_chars:
        return text
    return "...(truncated)...\n" + text[-max_chars:]


# ---------------------------------------------------------------------------
# Sample applications
# ---------------------------------------------------------------------------

def vite_files(tag, package_json_extra=None):
    pkg = {
        "name": "vite-" + tag, "private": True, "version": "0.0.0", "type": "module",
        "scripts": {"dev": "vite", "build": "vite build", "preview": "vite preview"},
        "devDependencies": {"vite": "^5.4.11"},
    }
    if package_json_extra:
        pkg.update(package_json_extra)
    return {
        "package.json": json.dumps(pkg),
        "index.html": (
            '<!doctype html>\n<html><body><div id="app"></div>'
            '<h1>hello from %s</h1>'
            '<script type="module" src="/src/main.js"></script></body></html>\n' % tag
        ),
        "src/main.js": 'document.getElementById("app").textContent = "vite is running";\n',
    }


def next_app_files(tag, next_config="const nextConfig = {};\nexport default nextConfig;\n"):
    return {
        "package.json": json.dumps({
            "name": tag, "private": True,
            "scripts": {"dev": "next dev", "build": "next build", "start": "next start"},
            "dependencies": {"next": "15.1.6", "react": "19.0.0", "react-dom": "19.0.0"},
        }),
        "next.config.mjs": next_config,
        "app/layout.js": (
            "export default function RootLayout({ children }) {\n"
            "  return (<html lang=\"en\"><body>{children}</body></html>);\n}\n"
        ),
        "app/page.js": (
            "export default function Home() {\n  return <h1>hello from %s</h1>;\n}\n" % tag
        ),
    }


def cases():
    out = []

    def add(name, files=None, expect=None, **kw):
        c = {"name": name, "files": files or {}, "expect": expect or ("hello from " + name)}
        c.update(kw)
        out.append(c)

    # ---------------- static ----------------
    add("static-html", {
        "index.html": "<!doctype html><html><body><h1>hello from static-html</h1></body></html>\n",
    })
    add("static-html-wrapped", {
        "index.html": "<!doctype html><html><body><h1>hello from static-html-wrapped</h1></body></html>\n",
    }, wrap="my-static-site")
    add("static-vite", vite_files("static-vite"))
    add("static-vite-pnpm", vite_files("static-vite-pnpm", {"packageManager": "pnpm@10.4.1"}))

    # ---------------- node ----------------
    add("node-express", {
        "package.json": json.dumps({
            "name": "express-app", "version": "1.0.0", "private": True, "main": "server.js",
            "scripts": {"start": "node server.js"}, "dependencies": {"express": "^4.21.2"},
        }),
        "server.js": (
            "const express = require('express');\n"
            "const app = express();\n"
            "const port = Number(process.env.PORT) || 3000;\n"
            "app.get('/', (req, res) => res.send('hello from node-express'));\n"
            "app.listen(port, '0.0.0.0', () => console.log('listening on ' + port));\n"
        ),
    })
    add("node-express-esm", {
        "package.json": json.dumps({
            "name": "express-esm", "version": "1.0.0", "private": True, "type": "module",
            "main": "server.js", "scripts": {"start": "node server.js"},
            "dependencies": {"express": "^4.21.2"},
        }),
        "server.js": (
            "import express from 'express';\n"
            "const app = express();\n"
            "const port = Number(process.env.PORT) || 3000;\n"
            "app.get('/', (req, res) => res.send('hello from node-express-esm'));\n"
            "app.listen(port, '0.0.0.0', () => console.log('listening on ' + port));\n"
        ),
    })
    add("node-next", next_app_files("node-next"))
    add("node-next-export", next_app_files(
        "node-next-export",
        "const nextConfig = { output: 'export', images: { unoptimized: true } };\nexport default nextConfig;\n",
    ))
    # Same Next.js static export, uploaded the way some zip tools (and exported
    # `out/` folders) store it: zero-byte folder markers without a trailing slash
    # ("_next/data") followed by files inside those folders.
    export_marker_files = next_app_files(
        "node-next-export-folder-markers",
        "const nextConfig = { output: 'export', images: { unoptimized: true } };\nexport default nextConfig;\n",
    )
    export_marker_files["_next/data/build123/index.json"] = '{"page":"/"}'
    export_marker_files["_next/static/chunks/main.js"] = "console.log('hi');\n"
    add("node-next-export-folder-markers", export_marker_files, zip_markers=["_next", "_next/data", "_next/static"])
    add("node-sveltekit", {
        "package.json": json.dumps({
            "name": "node-sveltekit", "private": True, "version": "0.0.1", "type": "module",
            "scripts": {"dev": "vite dev", "build": "vite build", "preview": "vite preview",
                        "prepare": "svelte-kit sync || echo ''"},
            "devDependencies": {
                "@sveltejs/adapter-node": "^5.2.11", "@sveltejs/kit": "^2.15.0",
                "@sveltejs/vite-plugin-svelte": "^5.0.0", "svelte": "^5.16.0", "vite": "^6.0.0",
            },
        }),
        "svelte.config.js": (
            "import adapter from '@sveltejs/adapter-node';\n"
            "const config = { kit: { adapter: adapter() } };\n"
            "export default config;\n"
        ),
        "vite.config.js": (
            "import { sveltekit } from '@sveltejs/kit/vite';\n"
            "import { defineConfig } from 'vite';\n"
            "export default defineConfig({ plugins: [sveltekit()] });\n"
        ),
        "src/app.html": (
            "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\" />"
            "<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\" />"
            "%sveltekit.head%</head><body><div style=\"display: contents\">%sveltekit.body%</div></body></html>\n"
        ),
        "src/routes/+page.svelte": "<h1>hello from node-sveltekit</h1>\n",
    })

    # ---------------- bun ----------------
    add("bun-http", {
        "package.json": json.dumps({
            "name": "bun-http", "module": "index.ts", "type": "module", "private": True,
            "scripts": {"start": "bun run index.ts"}, "packageManager": "bun@1.1.38",
        }),
        "bun.lock": '{\n  "lockfileVersion": 1,\n  "workspaces": {\n    "": {\n      "name": "bun-http"\n    }\n  },\n  "packages": {}\n}\n',
        "index.ts": (
            "const port = Number(process.env.PORT) || 3000;\n"
            "Bun.serve({ port, hostname: '0.0.0.0', fetch() { return new Response('hello from bun-http'); } });\n"
            "console.log('listening on ' + port);\n"
        ),
    })

    # ---------------- python ----------------
    add("python-fastapi", {
        "requirements.txt": "fastapi==0.115.6\nuvicorn==0.34.0\n",
        "main.py": (
            "from fastapi import FastAPI\n"
            "app = FastAPI()\n\n"
            "@app.get('/')\n"
            "def root():\n"
            "    return {'message': 'hello from python-fastapi'}\n"
        ),
    })
    add("python-fastapi-custom", {
        "requirements.txt": "fastapi==0.115.6\nuvicorn==0.34.0\n",
        "app/__init__.py": "",
        "app/main.py": (
            "from fastapi import FastAPI\n"
            "api = FastAPI()\n\n"
            "@api.get('/')\n"
            "def root():\n"
            "    return {'message': 'hello from python-fastapi-custom'}\n"
        ),
    })
    add("python-flask", {
        "requirements.txt": "flask==3.1.0\n",
        "app.py": (
            "from flask import Flask\n"
            "app = Flask(__name__)\n\n"
            "@app.get('/')\n"
            "def index():\n"
            "    return 'hello from python-flask'\n"
        ),
    })
    django_files = {
        "requirements.txt": "django==5.1.4\n",
        "manage.py": (
            "#!/usr/bin/env python\nimport os, sys\n"
            "if __name__ == '__main__':\n"
            "    os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'mysite.settings')\n"
            "    from django.core.management import execute_from_command_line\n"
            "    execute_from_command_line(sys.argv)\n"
        ),
        "mysite/__init__.py": "",
        "mysite/settings.py": (
            "from pathlib import Path\n"
            "BASE_DIR = Path(__file__).resolve().parent.parent\n"
            "SECRET_KEY = 'matrix-test-secret-key-not-for-production'\n"
            "DEBUG = True\n"
            "ALLOWED_HOSTS = ['*']\n"
            "INSTALLED_APPS = ['django.contrib.contenttypes', 'django.contrib.staticfiles']\n"
            "MIDDLEWARE = []\n"
            "ROOT_URLCONF = 'mysite.urls'\n"
            "TEMPLATES = []\n"
            "WSGI_APPLICATION = 'mysite.wsgi.application'\n"
            "DATABASES = {'default': {'ENGINE': 'django.db.backends.sqlite3', 'NAME': BASE_DIR / 'db.sqlite3'}}\n"
            "STATIC_URL = 'static/'\n"
            "DEFAULT_AUTO_FIELD = 'django.db.models.BigAutoField'\n"
            "USE_TZ = True\n"
        ),
        "mysite/urls.py": (
            "from django.http import HttpResponse\n"
            "from django.urls import path\n"
            "def home(request):\n"
            "    return HttpResponse('hello from python-django')\n"
            "urlpatterns = [path('', home)]\n"
        ),
        "mysite/wsgi.py": (
            "import os\n"
            "from django.core.wsgi import get_wsgi_application\n"
            "os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'mysite.settings')\n"
            "application = get_wsgi_application()\n"
        ),
    }
    add("python-django", django_files)
    add("python-pipenv", {
        "Pipfile": '[[source]]\nurl = "https://pypi.org/simple"\nverify_ssl = true\nname = "pypi"\n\n'
                   '[packages]\nflask = "*"\n\n[requires]\npython_version = "3.12"\n',
        "app.py": (
            "from flask import Flask\n"
            "app = Flask(__name__)\n\n"
            "@app.get('/')\n"
            "def index():\n"
            "    return 'hello from python-pipenv'\n"
        ),
    })
    add("python-pyproject", {
        "pyproject.toml": (
            "[build-system]\nrequires = [\"setuptools>=68\"]\nbuild-backend = \"setuptools.build_meta\"\n\n"
            "[project]\nname = \"pyproject-app\"\nversion = \"0.1.0\"\nrequires-python = \">=3.10\"\n"
            "dependencies = [\"flask>=3.0\"]\n\n"
            "[tool.setuptools]\npy-modules = [\"app\"]\n"
        ),
        "app.py": (
            "from flask import Flask\n"
            "app = Flask(__name__)\n\n"
            "@app.get('/')\n"
            "def index():\n"
            "    return 'hello from python-pyproject'\n"
        ),
    })

    # ---------------- php ----------------
    add("php-plain", {
        "index.php": "<?php echo 'hello from php-plain';\n",
    })
    # PHP app whose frontend build reads Composer's vendor/ directory (like
    # Filament's Tailwind preset/theme CSS): the asset build must run in a stage
    # where `composer install` has already populated vendor/.
    add("php-vendor-assets", {
        "composer.json": json.dumps({"require": {"php": "^8.2", "ralouphie/getallheaders": "^3.0"}}),
        "package.json": json.dumps({"name": "php-vendor-assets", "private": True, "scripts": {"build": "node build.js"}}),
        "build.js": (
            "const fs = require('fs');\n"
            "const vendorFile = 'vendor/ralouphie/getallheaders/composer.json';\n"
            "if (!fs.existsSync(vendorFile)) { console.error('vendor/ is missing during the asset build'); process.exit(1); }\n"
            "fs.mkdirSync('public/build', { recursive: true });\n"
            "fs.writeFileSync('public/build/app.css', 'body { color: #111; }');\n"
        ),
        "public/index.php": (
            "<?php\n"
            "header('Content-Type: text/plain');\n"
            "echo file_exists(__DIR__ . '/build/app.css') ? 'hello from php-vendor-assets' : 'missing built asset';\n"
        ),
    })
    add("php-laravel", expect="Laravel", source="git",
        repo_url="https://github.com/laravel/laravel", repo_branch="12.x", timeout=2400)

    # ---------------- go ----------------
    add("go-http", {
        "go.mod": "module example.com/hello\n\ngo 1.23\n",
        "main.go": (
            "package main\n\n"
            "import (\n\t\"fmt\"\n\t\"net/http\"\n\t\"os\"\n)\n\n"
            "func main() {\n"
            "\tport := os.Getenv(\"PORT\")\n\tif port == \"\" {\n\t\tport = \"3000\"\n\t}\n"
            "\thttp.HandleFunc(\"/\", func(w http.ResponseWriter, r *http.Request) {\n"
            "\t\tfmt.Fprint(w, \"hello from go-http\")\n\t})\n"
            "\tif err := http.ListenAndServe(\":\"+port, nil); err != nil {\n\t\tpanic(err)\n\t}\n}\n"
        ),
    })

    # ---------------- rust ----------------
    add("rust-axum", {
        "Cargo.toml": (
            "[package]\nname = \"rust-axum\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n"
            "[dependencies]\naxum = \"0.7\"\n"
            "tokio = { version = \"1\", features = [\"rt-multi-thread\", \"macros\", \"net\"] }\n"
        ),
        "src/main.rs": (
            "use axum::{routing::get, Router};\n\n"
            "#[tokio::main]\n"
            "async fn main() {\n"
            "    let port: u16 = std::env::var(\"PORT\").ok().and_then(|p| p.parse().ok()).unwrap_or(3000);\n"
            "    let app = Router::new().route(\"/\", get(|| async { \"hello from rust-axum\" }));\n"
            "    let listener = tokio::net::TcpListener::bind((\"0.0.0.0\", port)).await.unwrap();\n"
            "    axum::serve(listener, app).await.unwrap();\n"
            "}\n"
        ),
    }, timeout=2400)

    # ---------------- java ----------------
    add("java-maven", {
        "pom.xml": (
            "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
            "<project xmlns=\"http://maven.apache.org/POM/4.0.0\" "
            "xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\" "
            "xsi:schemaLocation=\"http://maven.apache.org/POM/4.0.0 https://maven.apache.org/xsd/maven-4.0.0.xsd\">\n"
            "  <modelVersion>4.0.0</modelVersion>\n"
            "  <parent>\n    <groupId>org.springframework.boot</groupId>\n"
            "    <artifactId>spring-boot-starter-parent</artifactId>\n"
            "    <version>3.4.1</version>\n    <relativePath/>\n  </parent>\n"
            "  <groupId>com.example</groupId>\n  <artifactId>demo</artifactId>\n  <version>0.0.1</version>\n"
            "  <properties><java.version>21</java.version></properties>\n"
            "  <dependencies>\n    <dependency>\n      <groupId>org.springframework.boot</groupId>\n"
            "      <artifactId>spring-boot-starter-web</artifactId>\n    </dependency>\n  </dependencies>\n"
            "  <build>\n    <plugins>\n      <plugin>\n        <groupId>org.springframework.boot</groupId>\n"
            "        <artifactId>spring-boot-maven-plugin</artifactId>\n      </plugin>\n    </plugins>\n  </build>\n"
            "</project>\n"
        ),
        "src/main/java/com/example/DemoApplication.java": (
            "package com.example;\n\n"
            "import org.springframework.boot.SpringApplication;\n"
            "import org.springframework.boot.autoconfigure.SpringBootApplication;\n"
            "import org.springframework.web.bind.annotation.GetMapping;\n"
            "import org.springframework.web.bind.annotation.RestController;\n\n"
            "@SpringBootApplication\n@RestController\npublic class DemoApplication {\n"
            "    public static void main(String[] args) {\n"
            "        SpringApplication.run(DemoApplication.class, args);\n    }\n\n"
            "    @GetMapping(\"/\")\n"
            "    public String home() {\n        return \"hello from java-maven\";\n    }\n}\n"
        ),
    }, timeout=2400)
    add("java-gradle", {
        "settings.gradle": "rootProject.name = 'gradle-demo'\n",
        "build.gradle": (
            "plugins {\n    id 'java'\n    id 'application'\n}\n\n"
            "repositories { mavenCentral() }\n\n"
            "application { mainClass = 'com.example.App' }\n\n"
            "jar { manifest { attributes 'Main-Class': 'com.example.App' } }\n"
        ),
        "src/main/java/com/example/App.java": (
            "package com.example;\n\n"
            "import com.sun.net.httpserver.HttpServer;\n"
            "import java.net.InetSocketAddress;\n"
            "import java.nio.charset.StandardCharsets;\n\n"
            "public class App {\n"
            "    public static void main(String[] args) throws Exception {\n"
            "        String envPort = System.getenv(\"SERVER_PORT\");\n"
            "        if (envPort == null) envPort = System.getenv(\"PORT\");\n"
            "        int port = Integer.parseInt(envPort == null ? \"3000\" : envPort);\n"
            "        HttpServer server = HttpServer.create(new InetSocketAddress(\"0.0.0.0\", port), 0);\n"
            "        server.createContext(\"/\", exchange -> {\n"
            "            byte[] body = \"hello from java-gradle\".getBytes(StandardCharsets.UTF_8);\n"
            "            exchange.sendResponseHeaders(200, body.length);\n"
            "            exchange.getResponseBody().write(body);\n"
            "            exchange.close();\n"
            "        });\n"
            "        server.start();\n"
            "    }\n}\n"
        ),
    }, timeout=2400)

    # ---------------- ruby ----------------
    add("ruby-sinatra", {
        "Gemfile": (
            "source \"https://rubygems.org\"\n"
            "gem \"sinatra\", \"~> 4.1\"\n"
            "gem \"rackup\", \"~> 2.2\"\n"
            "gem \"puma\", \"~> 6.5\"\n"
        ),
        "app.rb": (
            "require \"sinatra/base\"\n"
            "class App < Sinatra::Base\n"
            "  get \"/\" do\n"
            "    \"hello from ruby-sinatra\"\n"
            "  end\n"
            "end\n"
        ),
        "config.ru": "require_relative \"app\"\nrun App\n",
    })

    add("ruby-rails", {
        "Gemfile": (
            'source "https://rubygems.org"\n'
            'gem "rails", "~> 8.0.0"\n'
            'gem "puma", ">= 6.0"\n'
            'gem "rackup"\n'
        ),
        "bin/rails": (
            "#!/usr/bin/env ruby\n"
            'APP_PATH = File.expand_path("../config/application", __dir__)\n'
            'require_relative "../config/boot"\n'
            'require "rails/commands"\n'
        ),
        "config/boot.rb": (
            'ENV["BUNDLE_GEMFILE"] ||= File.expand_path("../Gemfile", __dir__)\n'
            'require "bundler/setup"\n'
        ),
        "config/application.rb": (
            'require_relative "boot"\n'
            'require "rails"\n'
            'require "action_controller/railtie"\n\n'
            'module MatrixApp\n'
            '  class Application < Rails::Application\n'
            '    config.load_defaults 8.0\n'
            '    config.secret_key_base = "matrix-rails-secret-key-base-0123456789abcdef0123456789abcdef"\n'
            '    config.hosts.clear\n'
            '    config.eager_load = true\n'
            '  end\n'
            'end\n'
        ),
        "config/environment.rb": 'require_relative "application"\nRails.application.initialize!\n',
        "config/environments/production.rb": "Rails.application.configure do\n  config.eager_load = true\nend\n",
        "config/routes.rb": (
            'Rails.application.routes.draw do\n'
            '  get "/", to: ->(_env) { [200, { "content-type" => "text/plain" }, ["hello from ruby-rails"]] }\n'
            'end\n'
        ),
        "config.ru": (
            'require_relative "config/environment"\n'
            'run Rails.application\n'
            'Rails.application.load_server\n'
        ),
        "app/controllers/application_controller.rb": "class ApplicationController < ActionController::Base\nend\n",
        "tmp/.keep": "", "log/.keep": "", "storage/.keep": "", "public/.keep": "",
    }, timeout=1800)

    # ---------------- dotnet ----------------
    def dotnet_files(tfm):
        return {
            "app.csproj": (
                "<Project Sdk=\"Microsoft.NET.Sdk.Web\">\n  <PropertyGroup>\n"
                "    <TargetFramework>%s</TargetFramework>\n"
                "    <Nullable>enable</Nullable>\n    <ImplicitUsings>enable</ImplicitUsings>\n"
                "  </PropertyGroup>\n</Project>\n" % tfm
            ),
            "Program.cs": (
                "var builder = WebApplication.CreateBuilder(args);\n"
                "var app = builder.Build();\n"
                "app.MapGet(\"/\", () => \"hello from dotnet-web\");\n"
                "app.Run();\n"
            ),
        }
    add("dotnet-web", dotnet_files("net8.0"))
    add("dotnet-web9", dotnet_files("net9.0"), expect="hello from dotnet-web")

    return out


# ---------------------------------------------------------------------------
# Runner
# ---------------------------------------------------------------------------

def wait_for_deployment(panel, dep_id, timeout, poll=2.0):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        last = panel.call("GET", "/deployments/" + dep_id)
        status = (last.get("deployment") or {}).get("status")
        if status in ("running", "failed", "cancelled"):
            return last
        time.sleep(poll)
    return last


def fetch_url(url, timeout=10):
    req = urllib.request.Request(url, headers={"User-Agent": "lowkey-runtime-matrix"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read(200000).decode(errors="replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read(50000).decode(errors="replace")
    except Exception as e:  # connection refused while the app is still starting
        return 0, str(e)


def wait_for_http(url, expect, timeout=45):
    deadline = time.time() + timeout
    last_status, last_body = 0, ""
    while time.time() < deadline:
        status, body = fetch_url(url)
        last_status, last_body = status, body
        if status == 200 and (not expect or expect in body):
            return True, status, body
        time.sleep(2)
    return False, last_status, last_body


def run_case(panel, project_id, case, args):
    name = case["name"]
    t0 = time.time()
    result = {"name": name, "status": "failed", "seconds": 0, "error": "", "runtime": "", "build_method": "",
              "url": "", "http_status": 0}
    app_id = None
    try:
        # Remove stale app with the same name in this project.
        for a in (panel.call("GET", "/applications?project_id=" + project_id) or {}).get("applications", []):
            if a.get("name") == name:
                try:
                    panel.call("DELETE", "/applications/" + a["id"])
                except ApiError:
                    pass

        source_type = case.get("source", "upload")
        payload = {
            "project_id": project_id, "name": name, "source_type": source_type,
            "build_method": case.get("build_method", "auto"), "port": case.get("port", 3000),
            "cpu_limit": case.get("cpu_limit", 0.5), "memory_limit_mb": case.get("memory_mb", 768),
            "health_check_path": case.get("health", "/"), "replicas": 1,
        }
        if case.get("runtime"):
            payload["runtime"] = case["runtime"]
        if case.get("runtime_version"):
            payload["runtime_version"] = case["runtime_version"]
        if source_type == "git":
            payload["repo_url"] = case["repo_url"]
            payload["repo_branch"] = case.get("repo_branch", "main")
        for k_src, k_dst in (("start_command", "start_command"), ("build_command", "build_command"),
                             ("install_command", "install_command"), ("publish_directory", "publish_directory"),
                             ("base_directory", "base_directory")):
            if case.get(k_src):
                payload[k_dst] = case[k_src]
        created = panel.call("POST", "/applications", payload)
        app = created["application"]
        app_id = app["id"]

        if source_type == "git":
            dep = panel.call("POST", "/applications/%s/deploy" % app_id)["deployment"]
        else:
            zip_bytes = make_zip(case["files"], wrap=case.get("wrap", ""), markers=case.get("zip_markers"))
            up = upload_source(panel, app_id, zip_bytes, deploy=True)
            dep = up["deployment"]
        dep_id = dep["id"]

        timeout = case.get("timeout", args.timeout)
        done = wait_for_deployment(panel, dep_id, timeout)
        dep = (done or {}).get("deployment") or {}
        logs = logs_text(done or {})
        result["runtime"] = dep.get("runtime_detected") or ""
        result["build_method"] = dep.get("build_method_used") or ""
        status = dep.get("status")
        if status != "running":
            err = dep.get("error") or "deployment did not succeed (status %s)" % status
            result["error"] = "deployment %s: %s\n--- deployment log tail ---\n%s" % (status, err, tail_text(logs))
            return result

        detail = panel.call("GET", "/applications/" + app_id)
        app_d = detail.get("application") or {}
        url = app_d.get("default_url") or ""
        result["url"] = url
        if not url:
            result["error"] = "deployment succeeded but no default_url was assigned\n--- log tail ---\n" + tail_text(logs)
            return result
        ok, http_status, body = wait_for_http(url, case.get("expect", ""), timeout=case.get("http_timeout", 45))
        result["http_status"] = http_status
        if not ok:
            result["error"] = "default URL %s did not serve the expected content (HTTP %s, expect %r)\n%s\n--- log tail ---\n%s" % (
                url, http_status, case.get("expect", ""), tail_text(body, 600), tail_text(logs))
            return result
        result["status"] = "passed"
        return result
    except Exception as e:
        result["error"] = "%s: %s" % (type(e).__name__, e)
        return result
    finally:
        result["seconds"] = round(time.time() - t0, 1)
        if app_id and not args.keep:
            try:
                panel.call("DELETE", "/applications/" + app_id)
            except Exception:
                pass


def main():
    ap = argparse.ArgumentParser(description="L0wkey buildpack runtime matrix")
    ap.add_argument("--only", default="", help="comma separated case names")
    ap.add_argument("--skip", default="", help="comma separated case names to skip")
    ap.add_argument("--timeout", type=int, default=DEFAULT_CASE_TIMEOUT, help="per-deployment timeout in seconds")
    ap.add_argument("--keep", action="store_true", help="keep apps after the run")
    ap.add_argument("--list", action="store_true", help="list case names and exit")
    ap.add_argument("--project", default=os.environ.get("MATRIX_PROJECT", "Runtime Matrix"))
    ap.add_argument("--report", default=os.environ.get("MATRIX_REPORT", ""), help="write JSON report here")
    args = ap.parse_args()

    all_cases = cases()
    if args.list:
        for c in all_cases:
            print(c["name"])
        return 0
    only = [x.strip() for x in args.only.split(",") if x.strip()]
    skip = set(x.strip() for x in args.skip.split(",") if x.strip())
    selected = [c for c in all_cases if (not only or c["name"] in only) and c["name"] not in skip]
    if only:
        missing = [n for n in only if n not in {c["name"] for c in all_cases}]
        if missing:
            sys.exit("unknown case(s): " + ", ".join(missing))

    base = os.environ.get("LOWKEY_URL", "http://127.0.0.1")
    token = os.environ.get("LOWKEY_API_TOKEN", "")
    if not token and os.environ.get("LOWKEY_TOKEN_FILE"):
        try:
            token = open(os.environ["LOWKEY_TOKEN_FILE"]).read().strip()
        except OSError:
            token = ""
    email = os.environ.get("LOWKEY_EMAIL", "")
    password = os.environ.get("LOWKEY_PASSWORD", "")
    if not token and not (email and password):
        sys.exit("set LOWKEY_API_TOKEN or LOWKEY_EMAIL + LOWKEY_PASSWORD")
    panel = Panel(base, token=token, email=email, password=password)
    admin = panel.login()
    print("panel: %s  user: %s" % (base, admin.get("email", "?")))

    nodes = (panel.call("GET", "/nodes") or {}).get("nodes", [])
    online = [n for n in nodes if n.get("connected") and n.get("status") == "online"]
    if not online:
        sys.exit("no connected worker node is online on this panel")
    print("worker node: %s (%s) agent %s" % (online[0].get("name"), online[0].get("id"), online[0].get("agent_version")))

    projects = (panel.call("GET", "/projects") or {}).get("projects", [])
    project = next((p for p in projects if p.get("name") == args.project), None)
    if project is None:
        project = panel.call("POST", "/projects", {"name": args.project,
                                                   "description": "Automated buildpack runtime verification"})["project"]
    project_id = project["id"]
    print("project: %s (%s)" % (args.project, project_id))
    print("cases: %d\n" % len(selected))

    results = []
    for i, case in enumerate(selected, 1):
        print("[%d/%d] %-24s ... " % (i, len(selected), case["name"]), end="", flush=True)
        res = run_case(panel, project_id, case, args)
        results.append(res)
        if res["status"] == "passed":
            print("PASS  %5.1fs  %s  %s" % (res["seconds"], res["runtime"] or "-", res["url"]))
        else:
            print("FAIL  %5.1fs  %s" % (res["seconds"], res["runtime"] or "-"))
            print("        " + res["error"].replace("\n", "\n        "))

    passed = [r for r in results if r["status"] == "passed"]
    failed = [r for r in results if r["status"] != "passed"]
    print("\n=== runtime matrix: %d passed, %d failed, %d total ===" % (len(passed), len(failed), len(results)))
    for r in results:
        print("  %-4s %-24s %6.1fs  %s" % ("PASS" if r["status"] == "passed" else "FAIL", r["name"], r["seconds"], r["runtime"] or "-"))
    if failed:
        print("\nfailed cases: " + ", ".join(r["name"] for r in failed))
    if args.report:
        with open(args.report, "w") as f:
            json.dump({"panel": base, "project_id": project_id, "results": results}, f, indent=2)
        print("report written to " + args.report)
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
