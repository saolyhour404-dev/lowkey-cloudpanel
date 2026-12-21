#!/usr/bin/env python3
"""End-to-end test for L0wkey Cloudpanel (runs inside WSL with real Docker).

Drives the real control plane API, enrolls a real agent binary, and validates:
auth/CSRF -> node enrollment (mTLS) -> metrics -> image & uploaded-source deployments
-> live health -> reverse proxy via Caddy -> managed PostgreSQL -> backup/restore
-> file manager -> cron -> worker -> platform backup -> rollback.
"""
import base64
import http.cookiejar
import io
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
import uuid
import zipfile

HOST = os.environ.get("E2E_HOST", "127.0.0.1")
BASE = f"http://{HOST}:8080/api/v1"
E2E = "/tmp/lowkey-e2e"
PASSED = []

jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))


class ApiError(Exception):
    def __init__(self, status, payload):
        super().__init__(f"HTTP {status}: {payload}")
        self.status = status
        self.payload = payload


def csrf():
    for c in jar:
        if c.name == "lk_csrf":
            return c.value
    return ""


def call(method, path, body=None, headers=None, auth=None, timeout=180, ok=(200, 201, 202)):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        if isinstance(body, (bytes, bytearray)):
            data = bytes(body)
        else:
            data = json.dumps(body).encode()
            hdrs.setdefault("Content-Type", "application/json")
    if csrf() and "X-CSRF-Token" not in hdrs and auth is None:
        hdrs["X-CSRF-Token"] = csrf()
    if auth:
        hdrs["Authorization"] = "Bearer " + auth
    req = urllib.request.Request(url, data=data, method=method, headers=hdrs)
    try:
        with opener.open(req, timeout=timeout) as resp:
            raw = resp.read()
            status = resp.status
    except urllib.error.HTTPError as e:
        raw = e.read()
        status = e.code
    try:
        payload = json.loads(raw.decode()) if raw else None
    except Exception:
        payload = raw.decode(errors="replace")
    if ok is not None and status not in ok:
        raise ApiError(status, payload)
    return payload


def check(name, cond, detail=""):
    if cond:
        PASSED.append(name)
        print(f"  [PASS] {name}")
    else:
        print(f"  [FAIL] {name} {detail}")
        raise AssertionError(f"{name}: {detail}")


def wait_until(fn, timeout, desc, interval=1.5):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            last = fn()
            if last:
                return last
        except ApiError as e:
            last = e
        time.sleep(interval)
    raise AssertionError(f"timeout waiting for {desc} (last={last})")


def section(title):
    print(f"\n=== {title} ===")


def main():
    section("Auth & setup")
    st = call("GET", "/auth/setup-status")
    if st["needs_setup"]:
        r = call("POST", "/auth/setup", {"name": "Owner", "email": "owner@lowkey.test", "password": "CorrectHorseBattery99!"})
        check("initial owner created via one-time setup", r["admin"]["role"] == "owner")
        again = call("POST", "/auth/setup", {"name": "X", "email": "x@lowkey.test", "password": "CorrectHorseBattery99!"}, ok=None)
        check("setup endpoint refuses a second owner", isinstance(again, dict) and "error" in again)
    lr = call("POST", "/auth/login", {"email": "owner@lowkey.test", "password": "CorrectHorseBattery99!"})
    check("admin login sets session", bool(lr.get("csrf_token")))
    bad = call("POST", "/auth/login", {"email": "owner@lowkey.test", "password": "wrong-password-123"}, ok=None)
    check("wrong password rejected", isinstance(bad, dict) and "error" in bad)

    # CSRF: temporarily strip the token.
    req = urllib.request.Request(BASE + "/projects", data=b'{"name":"csrf"}', method="POST", headers={"Content-Type": "application/json"})
    try:
        opener.open(req, timeout=20)
        csrf_ok = False
    except urllib.error.HTTPError as e:
        csrf_ok = e.code == 403
    check("CSRF token required for cookie-authenticated writes", csrf_ok)

    me = call("GET", "/auth/me")
    check("auth/me returns owner permissions", "admin" in me["permissions"])

    section("Project & node enrollment")
    proj = call("POST", "/projects", {"name": "E2E Project", "description": "end-to-end"})["project"]
    pid = proj["id"]
    node = call("POST", "/nodes", {
        "name": "e2e-node-1", "public_ip": "203.0.113.10", "ssh_port": 22, "agent_port": 9443,
        "location": "e2e-lab", "description": "ephemeral test node", "tags": ["e2e"], "labels": {"tier": "lab"},
    })["node"]
    nid = node["id"]
    enr = call("POST", f"/nodes/{nid}/enrollment-token")
    check("enrollment token generated", enr["token"].startswith("enr_") and "node.sh" in enr["install_command"])

    # A second token invalidates the first, so re-issue right before enrolling.
    enr = call("POST", f"/nodes/{nid}/enrollment-token")
    agent_dir = f"{E2E}/agent"
    env = dict(os.environ)
    r = subprocess.run(["sudo", "-n", f"{E2E}/bin/lowkey-agent", "enroll", "--control-plane", f"http://{HOST}:8080", "--enroll", enr["token"],
        "--config-dir", agent_dir, "--data-dir", f"{E2E}/agent-data", "--backup-dir", f"{E2E}/agent-backups",
        "--builds-dir", f"{E2E}/agent-builds", "--agent-port", "9443",
    ], capture_output=True, text=True, timeout=60)
    check("agent enrolled and received a certificate", r.returncode == 0, r.stderr + r.stdout)
    key_mode = subprocess.run(["sudo", "-n", "stat", "-c", "%a", f"{agent_dir}/agent.key"], capture_output=True, text=True).stdout.strip()
    check("private key written with mode 0600", key_mode == "600", key_mode)
    reuse = subprocess.run(["sudo", "-n", f"{E2E}/bin/lowkey-agent", "enroll", "--control-plane", f"http://{HOST}:8080", "--enroll", enr["token"],
        "--config-dir", agent_dir + "-reuse", "--data-dir", f"{E2E}/x",
    ], capture_output=True, text=True, timeout=60)
    check("enrollment token is single-use", reuse.returncode != 0)

    agent_log = open(f"{E2E}/logs/agent.log", "w")
    # The agent runs as root in production (systemd); mirror that here so it can manage
    # container-owned data directories on the node.
    agent = subprocess.Popen(["sudo", "-n", f"{E2E}/bin/lowkey-agent", "run", "--config", f"{agent_dir}/config.json"], stdout=agent_log, stderr=subprocess.STDOUT, start_new_session=True)
    with open(f"{E2E}/agent.pid", "w") as f:
        f.write(str(agent.pid))

    def node_online():
        n = call("GET", f"/nodes/{nid}")
        return n if n["node"]["connected"] and n["node"]["status"] == "online" else None

    nd = wait_until(node_online, 45, "agent to connect over mTLS and node to be online")
    check("agent connected over mTLS; node online", True)
    usage = wait_until(lambda: (lambda d: d["usage"] if d.get("usage") and d["usage"].get("mem_total_mb") else None)(call("GET", f"/nodes/{nid}")), 30, "node metrics")
    check("real node metrics reported (CPU/RAM/disk)", usage["mem_total_mb"] > 0 and usage["disk_total_mb"] > 0, str(usage))
    time.sleep(3)
    metrics = call("GET", f"/nodes/{nid}/metrics?range=1h")
    check("metrics history stored", len(metrics["metrics"]) >= 1)

    section("Application deployment from a prebuilt image")
    app = call("POST", "/applications", {
        "project_id": pid, "name": "Web Front", "source_type": "image", "build_method": "image",
        "docker_image": "nginxinc/nginx-unprivileged", "docker_tag": "1-alpine", "port": 8080, "replicas": 1,
        "cpu_limit": 0.25, "memory_limit_mb": 128, "health_check_path": "/",
    })["application"]
    aid = app["id"]
    check("application created (image source)", app["slug"] == "web-front")

    dep = call("POST", f"/applications/{aid}/deploy")["deployment"]
    dep1 = dep["id"]

    def dep_done(dep_id):
        d = call("GET", f"/deployments/{dep_id}")
        return d if d["deployment"]["status"] in ("running", "failed", "cancelled") else None

    res = wait_until(lambda: dep_done(dep1), 420, "first deployment to finish", interval=2)
    if res["deployment"]["status"] != "running":
        print(res["logs"][-3000:])
    check("image application deployed and healthy", res["deployment"]["status"] == "running", str(res["deployment"].get("error")))
    detail = call("GET", f"/applications/{aid}")
    check("replica recorded with loopback port", len(detail["replicas"]) == 1 and detail["replicas"][0]["host_port"] > 0,
          str(detail.get("replicas")))
    check("application status running with image ref", detail["application"]["status"] == "running" and detail["application"]["current_image"])
    pub_port = detail["application"].get("public_port")
    default_url = detail["application"].get("default_url")
    check("default access URL assigned from node public IP + random port",
          isinstance(pub_port, int) and pub_port > 0 and default_url == f"http://203.0.113.10:{pub_port}",
          f"port={pub_port} url={default_url}")
    check("deployment log records the default access URL",
          "Default access URL: http://203.0.113.10:%d" % pub_port in (res.get("logs") or ""), (res.get("logs") or "")[-500:])
    try:
        with urllib.request.urlopen(f"http://{HOST}:{pub_port}/", timeout=15) as dr:
            direct_status, direct_body = dr.status, dr.read().decode(errors="replace")
    except Exception as e:  # noqa
        direct_status, direct_body = 0, str(e)
    check("default domain serves the application directly on the random port",
          direct_status == 200 and "Welcome to nginx" in direct_body, f"status={direct_status} body={direct_body[:200]}")

    logs = call("GET", f"/applications/{aid}/logs?tail=50")
    check("container logs available", any("GET /" in c.get("lines", "") or "nginx" in c.get("lines", "").lower() for c in logs["containers"]),
          str(logs)[:300])
    m = call("GET", f"/applications/{aid}/metrics")
    check("container metrics available", len(m["stats"]) == 1 and m["stats"][0]["state"] == "running", str(m)[:300])

    section("Domain + Caddy reverse proxy")
    dom = call("POST", "/domains", {"domain": "app.example.test", "application_id": aid, "ssl_mode": "none"})
    check("domain created and proxy applied", "proxy_warning" not in dom, str(dom.get("proxy_warning")))
    time.sleep(1)
    # HTTP request through Caddy on port 80 with the Host header.
    proxy_req = urllib.request.Request(f"http://{HOST}/", headers={"Host": "app.example.test"})
    try:
        with urllib.request.urlopen(proxy_req, timeout=15) as pr:
            body = pr.read().decode(errors="replace")
            proxy_status = pr.status
    except Exception as e:  # noqa
        proxy_status, body = 0, str(e)
    check("Caddy proxies app.example.test to the container", proxy_status == 200 and "Welcome to nginx" in body,
          f"status={proxy_status} body={body[:200]}")
    # DNS verification endpoint (expected mismatch for a reserved test domain without records).
    v = call("POST", f"/domains/{dom['domain']['id']}/verify-dns")
    check("DNS verification runs and reports a status", v["verification"]["status"] in ("pending", "mismatch", "verified"))
    check("verify-dns also returns live certificate verification", "certificate_verification" in v
          and v["certificate_verification"]["status"] in ("skipped", "error", "verified", "pending"))
    dom_after = call("GET", f"/domains/{dom['domain']['id']}")["domain"]
    check("domain stores DNS check time and certificate check state",
          dom_after.get("dns_checked_at") is not None and dom_after.get("cert_verified") is False
          and dom_after.get("cert_checked_at") is not None, str(dom_after)[:400])
    cv = call("POST", f"/domains/{dom['domain']['id']}/verify-certificate")
    check("certificate verification endpoint responds (HTTP-only domain skipped)",
          cv["certificate_verification"]["status"] == "skipped")
    certs = call("GET", "/ssl/certificates")["certificates"]
    check("certificate records expose live verification fields", all("verified" in c and "checked_at" in c for c in certs))

    section("Rollback")
    dep2 = call("POST", f"/applications/{aid}/deploy")["deployment"]
    res2 = wait_until(lambda: dep_done(dep2["id"]), 300, "second deployment", interval=2)
    check("second deployment (redeploy) succeeded", res2["deployment"]["status"] == "running", res2["logs"][-1500:] if res2["deployment"]["status"] != "running" else "")
    rb = call("POST", f"/deployments/{dep1}/rollback")["deployment"]
    res3 = wait_until(lambda: dep_done(rb["id"]), 300, "rollback deployment", interval=2)
    check("rollback to first deployment succeeded", res3["deployment"]["status"] == "running" and res3["deployment"]["rollback_of"] == dep1,
          str(res3["deployment"].get("error")))
    detail = call("GET", f"/applications/{aid}")
    check("rollback re-pointed the application to the rollback deployment",
          detail["application"]["current_deployment_id"] == rb["id"] and detail["application"]["current_image"] == "nginxinc/nginx-unprivileged:1-alpine",
          str(detail["application"].get("current_image")))

    section("Start / stop / restart controls")
    call("POST", f"/applications/{aid}/actions/stop")
    check("application stopped", call("GET", f"/applications/{aid}")["application"]["status"] == "stopped")
    call("POST", f"/applications/{aid}/actions/start")
    check("application started", call("GET", f"/applications/{aid}")["application"]["status"] == "running")
    call("POST", f"/applications/{aid}/actions/restart")
    check("application restarted", call("GET", f"/applications/{aid}")["application"]["status"] == "running")

    section("ZIP upload + Dockerfile build + static buildpack")
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("Dockerfile", "FROM nginxinc/nginx-unprivileged:1-alpine\nCOPY index.html /usr/share/nginx/html/index.html\n")
        z.writestr("index.html", "<h1>uploaded-dockerfile-app</h1>")
    app2 = call("POST", "/applications", {"project_id": pid, "name": "Uploaded Dockerfile", "source_type": "upload", "port": 8080, "cpu_limit": 0.25, "memory_limit_mb": 128})["application"]
    boundary = "----lowkey" + uuid.uuid4().hex
    mp = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"source.zip\"\r\nContent-Type: application/zip\r\n\r\n").encode() + buf.getvalue() + f"\r\n--{boundary}--\r\n".encode()
    up = call("POST", f"/applications/{app2['id']}/source?deploy=true", body=mp, headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})
    check("ZIP source accepted with checksum", len(up["artifact"]["sha256"]) == 64 and "deployment" in up, str(up)[:300])
    res4 = wait_until(lambda: dep_done(up["deployment"]["id"]), 420, "uploaded Dockerfile build", interval=2)
    if res4["deployment"]["status"] != "running":
        print(res4["logs"][-3000:])
    check("uploaded Dockerfile built with BuildKit and deployed", res4["deployment"]["status"] == "running", str(res4["deployment"].get("error")))
    check("runtime detected as dockerfile", res4["deployment"].get("build_method_used") == "dockerfile")

    # Static buildpack (no Dockerfile): generated multi-stage Dockerfile.
    buf2 = io.BytesIO()
    with zipfile.ZipFile(buf2, "w") as z:
        z.writestr("index.html", "<h1>static-buildpack-app</h1>")
    app3 = call("POST", "/applications", {"project_id": pid, "name": "Static Buildpack", "source_type": "upload", "build_method": "auto", "port": 8080, "cpu_limit": 0.25, "memory_limit_mb": 128})["application"]
    mp2 = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"site.zip\"\r\nContent-Type: application/zip\r\n\r\n").encode() + buf2.getvalue() + f"\r\n--{boundary}--\r\n".encode()
    up2 = call("POST", f"/applications/{app3['id']}/source?deploy=true", body=mp2, headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})
    res5 = wait_until(lambda: dep_done(up2["deployment"]["id"]), 600, "static buildpack deployment", interval=2)
    if res5["deployment"]["status"] != "running":
        print(res5["logs"][-3000:])
    check("static site auto-detected, generated Dockerfile built and deployed", res5["deployment"]["status"] == "running", str(res5["deployment"].get("error")))

    section("Environment variables (encrypted, masked, reveal audited)")
    ev = call("POST", f"/applications/{aid}/env", {"key": "SECRET_TOKEN", "value": "super-secret-value-123", "is_secret": True, "scope": "runtime"})
    check("secret env var stored masked", ev["env"]["value"] is None and ev["env"]["masked"].startswith("•"))
    evs = call("GET", f"/applications/{aid}/env")["env"]
    check("env list masks secrets", all(e["value"] is None for e in evs if e["key"] == "SECRET_TOKEN"))
    rev = call("POST", f"/env/{ev['env']['id']}/reveal")
    check("explicit reveal returns decrypted value", rev["value"] == "super-secret-value-123")
    plain = call("POST", f"/applications/{aid}/env", {"key": "APP_MODE", "value": "production", "is_secret": False})
    check("non-secret env returned in list", any(e["key"] == "APP_MODE" and e["value"] == "production" for e in call("GET", f"/applications/{aid}/env")["env"]))

    section("File manager & volume backup/restore")
    vol = call("POST", f"/applications/{aid}/volumes", {"name": "data", "mount_path": "/usr/share/nginx/html/files"})["volume"]
    vid = vol["id"]
    call("POST", "/files/mkdir", {"volume_id": vid, "path": "docs"})
    content = base64.b64encode(b"hello from the file manager\n").decode()
    call("PUT", "/files/write", {"volume_id": vid, "path": "docs/readme.txt", "content": content})
    rd = call("GET", f"/files/read?volume_id={vid}&path=docs/readme.txt")
    check("file write + read roundtrip", rd["content"] == "hello from the file manager\n" and not rd["is_binary"])
    traversal = call("GET", f"/files/read?volume_id={vid}&path=../../etc/passwd", ok=None)
    check("path traversal rejected", isinstance(traversal, dict) and "error" in traversal)
    lst = call("GET", f"/files/list?volume_id={vid}&path=.")
    check("directory listing works", any(e["name"] == "docs" and e["is_dir"] for e in lst["entries"]))
    vb = call("POST", "/backups", {"type": "volume", "target_id": vid})["backup"]

    def backup_done(bid):
        b = call("GET", f"/backups/{bid}")["backup"]
        return b if b["status"] in ("completed", "failed") else None

    vb = wait_until(lambda: backup_done(vb["id"]), 120, "volume backup")
    check("volume backup completed and verified", vb["status"] == "completed" and vb["verified"], str(vb.get("error")))
    call("DELETE", f"/files?volume_id={vid}&path=docs/readme.txt")
    rr = call("POST", f"/backups/{vb['id']}/restore", {"confirm": vb["name"]})
    check("volume restore queued", rr.get("ok") is True)
    wait_until(lambda: call("GET", f"/files/read?volume_id={vid}&path=docs/readme.txt", ok=None) and True, 30, "volume restore")
    back = wait_until(lambda: (lambda d: d if d.get("content") == "hello from the file manager\n" else None)(call("GET", f"/files/read?volume_id={vid}&path=docs/readme.txt", ok=None)), 30, "restored file content")
    check("volume restore brought deleted file back", back["content"] == "hello from the file manager\n")

    section("Managed PostgreSQL: create, backup, mutate, restore, delete")
    db = call("POST", "/databases", {"project_id": pid, "name": "Main DB", "type": "postgres", "version": "16", "cpu_limit": 0.5, "memory_limit_mb": 256, "storage_mb": 512})["database"]
    dbid = db["id"]

    def db_ready():
        d = call("GET", f"/databases/{dbid}")["database"]
        return d if d["status"] in ("running", "failed") else None

    db = wait_until(db_ready, 300, "postgres provisioning", interval=2)
    if db["status"] != "running":
        print(call("GET", f"/databases/{dbid}"))
    check("postgres provisioned on node", db["status"] == "running", str(db.get("status_message")))
    dconn = call("GET", f"/databases/{dbid}")
    check("database has no public port by default", dconn["database"]["external_access"] is False and "external_port" not in dconn["connection"] or dconn["connection"].get("external_port") is None)
    creds = call("POST", f"/databases/{dbid}/credentials/reveal")
    check("database credentials reveal returns password + URI", creds["password"] and creds["uri"].startswith("postgresql://"))

    cname = db["container_name"]
    subprocess.run(["docker", "exec", cname, "psql", "-U", "lowkey", "-d", "main_db", "-c", "CREATE TABLE t (v text); INSERT INTO t VALUES ('before-backup');"], check=True, capture_output=True)
    b = call("POST", "/backups", {"type": "database", "target_id": dbid})["backup"]
    b = wait_until(lambda: backup_done(b["id"]), 180, "database backup")
    check("database backup completed and verified (pg_dump)", b["status"] == "completed" and b["verified"] and b["file_name"].endswith(".dump"), str(b.get("error")))
    ver = call("POST", f"/backups/{b['id']}/verify")
    check("stored database backup re-verified", ver["verified"] is True)
    subprocess.run(["docker", "exec", cname, "psql", "-U", "lowkey", "-d", "main_db", "-c", "UPDATE t SET v = 'after-backup';"], check=True, capture_output=True)
    call("POST", f"/backups/{b['id']}/restore", {"confirm": b["name"]})
    val = wait_until(lambda: subprocess.run(["docker", "exec", cname, "psql", "-U", "lowkey", "-d", "main_db", "-tAc", "SELECT v FROM t"], capture_output=True, text=True).stdout.strip() == "before-backup" or None, 120, "database restore")
    check("database restore reverted mutated row (pg_restore)", val)
    # Wrong confirmation must be rejected.
    bad_conf = call("POST", f"/backups/{b['id']}/restore", {"confirm": "nope"}, ok=None)
    check("restore requires exact backup name confirmation", isinstance(bad_conf, dict) and "error" in bad_conf)

    section("Worker & cron job")
    wk = call("POST", "/workers", {"application_id": aid, "name": "Queue Worker", "worker_type": "queue", "command": "while true; do echo worker-tick; sleep 4; done", "replicas": 1, "concurrency": 4, "cpu_limit": 0.1, "memory_limit_mb": 64, "restart_policy": "unless-stopped"})["worker"]
    wd = call("POST", f"/workers/{wk['id']}/actions/deploy")
    wid = wait_until(lambda: (lambda d: d["worker"]["status"] == "running" and d)(call("GET", f"/workers/{wk['id']}")), 90, "worker running")
    check("worker container deployed and running", len(wid["worker"]["container_names"]) == 1)
    wl = wait_until(lambda: (lambda d: any("worker-tick" in c.get("lines", "") for c in d["containers"]) and d)(call("GET", f"/workers/{wk['id']}/logs?tail=30")), 40, "worker logs")
    check("worker logs streamed", True)
    call("POST", f"/workers/{wk['id']}/actions/stop")
    check("worker stopped", call("GET", f"/workers/{wk['id']}")["worker"]["status"] == "stopped")
    call("DELETE", f"/workers/{wk['id']}")

    cj = call("POST", "/cron-jobs", {"application_id": aid, "name": "Echo Job", "schedule": "*/5 * * * *", "timezone": "UTC", "command": "echo hello-cron-$(date +%s)"})["cron_job"]
    run = call("POST", f"/cron-jobs/{cj['id']}/run")["run"]
    rr = wait_until(lambda: (lambda d: d["run"] if d["run"]["status"] in ("success", "failed") else None)(call("GET", f"/cron-runs/{run['id']}")), 60, "cron run")
    check("cron job executed in one-off container", rr["status"] == "success" and "hello-cron-" in rr["output"] and rr["exit_code"] == 0, str(rr)[:400])
    badcron = call("POST", "/cron-jobs", {"application_id": aid, "name": "Bad", "schedule": "not a cron", "command": "echo x"}, ok=None)
    check("invalid cron expression rejected", isinstance(badcron, dict) and badcron.get("error", {}).get("code") == "validation_failed")

    section("Platform backup (pg_dump + config) and verification")
    pb = call("POST", "/backups", {"type": "platform"})["backup"]
    pb = wait_until(lambda: backup_done(pb["id"]), 180, "platform backup", interval=2)
    check("platform backup completed and verified", pb["status"] == "completed" and pb["verified"] and pb["file_name"].endswith(".tar.gz"), str(pb.get("error")))
    pv = call("POST", f"/backups/{pb['id']}/verify")
    check("platform backup archive integrity re-verified", pv["verified"] is True)
    dreq = urllib.request.Request(BASE + f"/backups/{pb['id']}/download")
    dreq.add_header("Cookie", "; ".join(f"{c.name}={c.value}" for c in jar))
    with opener.open(dreq, timeout=60) as dr:
        archive = dr.read()
    check("platform backup archive downloadable", len(archive) > 1000 and archive[:2] == b"\x1f\x8b")

    section("Monitoring, logs, alerts, activity, search, templates")
    ov = call("GET", "/monitoring/overview")
    check("monitoring overview returns nodes and thresholds", len(ov["nodes"]) >= 1 and ov["thresholds"]["cpu_percent"] > 0)
    alert_list = call("GET", "/alerts?status=all")
    check("alerts endpoint works", "alerts" in alert_list)
    logs = call("GET", "/logs?limit=20")
    check("system logs populated with audit/agent events", logs["total"] > 0 and len(logs["items"]) > 0)
    act = call("GET", "/activity?limit=10")
    check("activity/audit trail records actions", act["total"] > 10 and any(a["action"] == "agent.enrolled" for a in call("GET", "/activity?action_prefix=agent.enrolled")["items"]))
    srch = call("GET", "/search?q=web")
    check("global search finds the application", any(a["name"] == "Web Front" for a in srch["applications"]))
    tpl = call("GET", "/templates")
    check("templates and catalogs available", len(tpl["templates"]) >= 10 and len(tpl["runtimes"]) >= 8)
    exts = call("GET", "/extensions")
    check("extensions catalog available", len(exts["catalog"]) >= 15)
    secu = call("GET", "/security/events")
    check("security events include failed login", secu["summary"]["failed_logins_24h"] >= 1)
    net = call("GET", "/networking")
    check("networking overview lists node networks", len(net["nodes"]) >= 1 and net["nodes"][0]["networks"])

    section("Containers, node commands, agent status API & API tokens")
    cont = call("GET", f"/nodes/{nid}/containers")
    check("node containers listed via agent", any("lk-web-front" in c["container_name"] for c in cont["containers"]), str(cont)[:300])
    cmds = call("GET", f"/nodes/{nid}/commands")
    check("node commands recorded", len(cmds["commands"]) > 0)
    tok = call("POST", "/auth/api-tokens", {"name": "e2e-cli", "scopes": ["read"]})
    bearer = tok["token"]
    apps_b = call("GET", "/applications", auth=bearer)
    check("scoped API token works for reads", len(apps_b["applications"]) >= 3)
    deny = call("POST", "/projects", {"name": "should-fail"}, auth=bearer, ok=None)
    check("read-only API token rejected for writes", isinstance(deny, dict) and deny.get("error", {}).get("code") == "forbidden")
    call("DELETE", f"/auth/api-tokens/{tok['api_token']['id']}")

    # Optional cleanup of database container to leave a clean node.
    call("DELETE", f"/databases/{dbid}?delete_volume=true&confirm=Main%20DB")
    check("database removed with explicit data deletion confirmation", call("GET", f"/databases/{dbid}", ok=None).get("error", {}).get("code") == "not_found")

    print(f"\nALL {len(PASSED)} E2E CHECKS PASSED")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:  # noqa
        print("\nE2E FAILED:", e)
        for name in ("api.log", "agent.log"):
            p = f"{E2E}/logs/{name}"
            if os.path.exists(p):
                print(f"\n--- tail {name} ---")
                with open(p, errors="replace") as f:
                    lines = f.readlines()
                    print("".join(lines[-25:]))
        sys.exit(1)
