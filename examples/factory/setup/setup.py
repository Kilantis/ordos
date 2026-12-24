#!/usr/bin/env python3
"""Prepare and configure the factory example. Safe to repeat.

  init    generate the ordos master key and store the account password, once, and
          write the ordos, identity and board configurations from users.yaml and the environment
  setup   configure ordos, ordos-board and Gitea, deploy the definitions

Environment (see .env.example): ORDOS_URL, BOARD_URL, GIT_URL and APP_URL are
the addresses people open; ORDOS_PORT and BOARD_PORT the ports ordos and the
board listen on; TLS is native (ordos and the board serve HTTPS with their own
certificate authorities) or proxy (they serve HTTP behind a reverse proxy that
terminates TLS). CLAUDE_CODE_OAUTH_TOKEN, when set, is the Claude account token
Claude Code uses instead of OpenRouter.

Files, in the secrets volume mounted at /run/factory:
  setup/password            the shared demo password
  ordos/config.yaml         ordos's configuration
  ordos/ordos.yaml          ordos's master key, initial password and OIDC secret
  identity/identity.yaml    login accounts, client registration and key paths
  board/config.yaml         the board's configuration
  board/board.yaml          the board's initial password and OIDC secret
  gitea/password            the Gitea administrator's password
  setup/*                   tokens and keys the setup creates
"""
import base64
import json
import os
import re
import secrets
import shutil
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from uuid import UUID

import yaml


def origin(name, default):
    return (os.environ.get(name) or default).rstrip("/")


# The password of every account when FACTORY_PASSWORD is empty, as in the Rooms demo.
DEFAULT_PASSWORD = "demo12345678"
# Addresses people open. ordos and the board also use theirs as issuer and audience.
ORDOS = origin("ORDOS_URL", "https://ordos.localhost:8444")
BOARD = origin("BOARD_URL", "https://board.localhost:8443")
GITEA = origin("GIT_URL", "http://git.localhost:3000")
ROOMS = origin("APP_URL", "http://rooms.localhost:8080")
ORDOS_PORT = os.environ.get("ORDOS_PORT") or "8444"
BOARD_PORT = os.environ.get("BOARD_PORT") or "8443"
FACTORY_PROJECT_ID = os.environ.get("FACTORY_PROJECT_ID") or "rooms"
FACTORY_NETWORK = os.environ.get("FACTORY_NETWORK") or "ordos-factory"
NATIVE_TLS = (os.environ.get("TLS") or "native") != "proxy"
SCHEME = "https" if NATIVE_TLS else "http"
# Addresses inside the Compose network.
ORDOS_INTERNAL = f"{SCHEME}://ordos:{ORDOS_PORT}"
BOARD_INTERNAL = f"{SCHEME}://board:{BOARD_PORT}"
GITEA_INTERNAL = "http://gitea:3000"
ROOMS_INTERNAL = "http://rooms:8080"

IDENTITY_PORT = int(os.environ.get("IDENTITY_PORT") or "9443")
ISSUER = f"https://identity.localhost:{IDENTITY_PORT}"
SECRETS = Path("/run/factory")
TRUST = Path("/run/factory-trust")
STATE = SECRETS / "setup"
DEFINITIONS = Path("/opt/factory/definitions")
APP = Path("/opt/factory/app")

GITEA_ADMIN = "gitea-admin"
BOT = "factory"
REPOSITORY = "rooms"
# What jobs may do on the board through the `ordos` federation.
JOB_PERMISSIONS = [
    "intents.list", "intents.get", "intents.create", "intents.update",
    "intents.close", "intents.transition", "intents.reorder",
    "intents.dependencies.list", "intents.notifications.list", "notifications.list",
    "runs.list", "runs.get", "runs.create", "runs.update",
    "intents.proof.get", "intents.proof.update",
    "intents.comments.list", "intents.comments.create", "intents.comments.update",
    "intents.comments.delete",
    "process.get", "objects.get", "objects.create",
    "topics.list", "topics.get", "topics.comments.list", "topics.comments.create",
]

# People move intents forward; ordos ends refinement, develop and deliver.
STATES = [
    {"key": "draft", "name": "Draft", "note": "An idea, written on the board or created from a brainstorming. Discuss it in its comments.", "outside": False},
    {"key": "refinement", "name": "Refinement", "note": "ordos shapes the intent and asks its questions, then moves it to Intent review.", "outside": False},
    {"key": "intent-review", "name": "Intent review", "note": "A person rereads the intent and answers its questions in comments, then moves it to Develop.", "outside": False},
    {"key": "develop", "name": "Develop", "note": "ordos codes the intent, proves it and opens the pull request, then moves it to Review.", "outside": False},
    {"key": "review", "name": "Review", "note": "A person rereads the pull request and the proof; comments may ask for changes. Then moves it to Deliver.", "outside": False},
    {"key": "deliver", "name": "Deliver", "note": "ordos merges and deploys Rooms, then moves the intent to Done.", "outside": False},
    {"key": "done", "name": "Done", "note": "Merged and deployed.", "outside": False},
]

WEBHOOKS = [
    {"id": "ordos-refine", "name": "ordos: refine", "trigger": "refinement",
     "body": {"event": "refine", "intent": "{{intent.id}}"}},
    {"id": "ordos-develop", "name": "ordos: develop", "trigger": "develop",
     "body": {"event": "develop", "intent": "{{intent.id}}"}},
    {"id": "ordos-deliver", "name": "ordos: deliver", "trigger": "deliver",
     "body": {"event": "deliver", "intent": "{{intent.id}}"}},
    {"id": "ordos-comment", "name": "ordos: answer comments", "trigger": "intent.comment",
     "body": {"event": "comment", "intent": "{{intent.id}}", "comment": "{{comment.id}}"}},
    {"id": "ordos-brainstorming", "name": "ordos: brainstorming", "trigger": "topic.message",
     "body": {"event": "brainstorm", "topic": "{{topic.id}}", "comment": "{{comment.id}}"}},
]

# Prices per million tokens of the default models, so ordos reports costs.
PRICES = {
    "anthropic/claude-sonnet-5.5": {"input": 2, "output": 10, "cached-input": 0.2},
    "anthropic/claude-haiku-5.5": {"input": 0.1, "output": 0.5, "cached-input": 0.01},
}


def log(message):
    print(message, flush=True)


def read(path):
    return Path(path).read_text().strip()


def write_private(path, text, owner=None):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(text)
    temporary.chmod(0o600)
    if owner is not None:
        os.chown(temporary, owner, owner)
    temporary.replace(path)


# --- init -------------------------------------------------------------------

def identity_tls(directory):
    """Issue a local server certificate and give only its public CA to the clients."""
    ca = SECRETS / "ordos/identity-ca.pem"
    certificate = directory / "identity.crt"
    key = directory / "identity.key"
    if ca.exists() and key.exists() and certificate.exists():
        check = subprocess.run(["openssl", "x509", "-in", str(certificate), "-checkend",
                                "86400", "-noout"], stdout=subprocess.DEVNULL)
        if check.returncode == 0 and subprocess.run(
                ["openssl", "verify", "-x509_strict", "-CAfile", str(ca), str(certificate)],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
            return

    # Discard the CA private key after issuing this single certificate.
    with tempfile.TemporaryDirectory() as work:
        def openssl(*args):
            subprocess.run(["openssl", *args], cwd=work, check=True, stderr=subprocess.PIPE)

        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "366",
                "-subj", "/CN=Factory Identity CA", "-addext", "basicConstraints=critical,CA:TRUE",
                "-addext", "keyUsage=critical,keyCertSign,cRLSign",
                "-keyout", "ca.key", "-out", "ca.pem")
        openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=identity.localhost",
                "-addext", "subjectAltName=DNS:identity.localhost",
                "-addext", "basicConstraints=critical,CA:FALSE", "-addext", "extendedKeyUsage=serverAuth",
                "-keyout", "identity.key", "-out", "request.csr")
        openssl("x509", "-req", "-in", "request.csr", "-copy_extensions", "copy",
                "-CA", "ca.pem", "-CAkey", "ca.key", "-days", "365", "-out", "identity.crt")
        write_private(key, (Path(work) / "identity.key").read_text(), owner=65532)
        write_private(certificate, (Path(work) / "identity.crt").read_text(), owner=65532)
        ca.write_bytes((Path(work) / "ca.pem").read_bytes())


class UsersLoader(yaml.SafeLoader):
    def construct_mapping(self, node, deep=False):
        mapping = super().construct_mapping(node, deep)
        if len(mapping) != len(node.value):
            raise ValueError(f"duplicate key near line {node.start_mark.line + 1}")
        return mapping


def load_users(path):
    """Validate all identities and mappings before writing configuration or calling APIs."""
    def identifier(value):
        return isinstance(value, str) and re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}", value)

    document = yaml.load(path.read_text(), Loader=UsersLoader)
    if not isinstance(document, dict) or set(document) != {"users"}:
        raise ValueError("expected a users list")
    users = document["users"]
    if not isinstance(users, list) or not users:
        raise ValueError("users must be a non-empty list")
    logins, subjects = set(), set()
    accounts = {"ordos": set(), "board": set()}
    for index, user in enumerate(users, 1):
        if not isinstance(user, dict) or user.keys() - {"login", "name", "subject", "ordos", "board", "gitea"}:
            raise ValueError(f"user {index}: invalid entry or unknown field")
        login, name, subject = user.get("login"), user.get("name"), user.get("subject")
        if not identifier(login) or login.lower() in logins:
            raise ValueError(f"user {index}: invalid or duplicate login")
        logins.add(login.lower())
        if not isinstance(name, str) or not name.strip():
            raise ValueError(f"{login}: name is required")
        try:
            if not isinstance(subject, str) or str(UUID(subject)) != subject or subject in subjects:
                raise ValueError
        except ValueError:
            raise ValueError(f"{login}: expected a unique lowercase UUID subject") from None
        subjects.add(subject)
        if not isinstance(user.get("gitea", False), bool):
            raise ValueError(f"{login}: gitea must be a boolean")
        if user.get("gitea") and login.lower() in (BOT, GITEA_ADMIN):
            raise ValueError(f"{login}: reserved Gitea account")
        for app, seen in accounts.items():
            if app not in user:
                continue
            grant = user[app]
            if not isinstance(grant, dict) or set(grant) != {"account", "roles"}:
                raise ValueError(f"{login}: expected {app} account and roles")
            account, roles = grant["account"], grant["roles"]
            if not identifier(account) or account.lower() == "admin" or account in seen:
                raise ValueError(f"{login}: invalid, reserved or duplicate {app} account")
            seen.add(account)
            if (not isinstance(roles, list) or not roles or not all(map(identifier, roles))
                    or len(set(roles)) != len(roles)):
                raise ValueError(f"{login}: expected distinct {app} roles")
    for app, seen in accounts.items():
        if not seen:
            raise ValueError(f"{app} requires at least one OIDC account")
    return users


def configure_oidc(password, users):
    """Register each application separately and keep the client secrets stable."""
    os.chown("/data/identity", 65532, 65532)
    directory = SECRETS / "identity"
    directory.mkdir(exist_ok=True)
    identity_tls(directory)
    (SECRETS / "board/identity-ca.pem").write_bytes((SECRETS / "ordos/identity-ca.pem").read_bytes())
    clients = []
    for app, client_id, origin_url, filename in (
        ("ordos", "ordos", ORDOS, "oidc-secret"),
        ("board", "ordos-board", BOARD, "board-oidc-secret"),
    ):
        stored = STATE / filename
        if not stored.exists():
            write_private(stored, secrets.token_urlsafe(32) + "\n")
        secret = read(stored)
        credentials = SECRETS / app / f"{app}.yaml"
        base = "".join(line for line in credentials.read_text().splitlines(keepends=True)
                       if not line.startswith("oidc-client-secret:"))
        write_private(credentials, base + f"oidc-client-secret: {json.dumps(secret)}\n")
        clients.append({"id": client_id, "secret": secret,
                        "redirect": origin_url + "/api/v1/auth/oidc/callback",
                        "post_logout_redirect_uri": origin_url + "/sign-in"})
    accounts = []
    for user in users:
        username, subject = user["login"], user["subject"]
        hashed = subprocess.check_output(
            ["htpasswd", "-niBC", "12", username], input=password + "\n", text=True,
        ).strip().split(":", 1)[1]
        accounts.append({"sub": subject, "username": username, "bcrypt": hashed})
    provider = {
        "issuer": ISSUER,
        "listen": f"0.0.0.0:{IDENTITY_PORT}",
        "certificate": "/config/identity.crt",
        "key": "/config/identity.key",
        "signing_key": "/data/signing.pem",
        "accounts": accounts,
        "clients": clients,
    }
    write_private(directory / "identity.yaml", json.dumps(provider, indent=2) + "\n", owner=65532)


def init(users):
    for name in ("setup", "ordos", "board", "gitea"):
        (SECRETS / name).mkdir(parents=True, exist_ok=True)
    stored = STATE / "password"
    wanted = os.environ.get("FACTORY_PASSWORD", "") or DEFAULT_PASSWORD
    if stored.exists():
        password = read(stored)
        if wanted != password:
            log("FACTORY_PASSWORD differs from the password already in use; it is ignored. "
                "Reset with docker compose down -v to change it.")
    else:
        if not 12 <= len(wanted.encode()) <= 72:
            sys.exit("FACTORY_PASSWORD must be 12 to 72 bytes long")
        password = wanted
        write_private(stored, password + "\n")
    if not (SECRETS / "ordos/ordos.yaml").exists():
        key = base64.b64encode(secrets.token_bytes(32)).decode()
        write_private(SECRETS / "ordos/ordos.yaml",
                      f"master-key: {key}\ninitial-password: {json.dumps(password)}\n")
    if not (SECRETS / "board/board.yaml").exists():
        write_private(SECRETS / "board/board.yaml", f"initial-password: {json.dumps(password)}\n")
    configure_oidc(password, users)
    write_configurations(users)
    # Gitea runs as user 1000.
    write_private(SECRETS / "gitea/password", password + "\n", owner=1000)
    os.chown(SECRETS / "gitea", 1000, 1000)
    log("Secrets ready")


def oidc_settings(client_id, users, app):
    mapping = {user["subject"]: user[app]["account"] for user in users if app in user}
    return f"""oidc:
  issuer: {ISSUER}
  client-id: {client_id}
  ca-file: /run/factory/identity-ca.pem
  users: {json.dumps(mapping)}"""


def write_configurations(users):
    """ordos's and the board's config.yaml, from the environment, at every start."""
    tls = "" if NATIVE_TLS else "https: false  # A reverse proxy terminates TLS\n"
    (SECRETS / "ordos/config.yaml").write_text(f"""# Written by the init service from .env; see docs/configuration.md.
listen: 0.0.0.0:{ORDOS_PORT}
api-url: {ORDOS}
# Job containers use the service name.
worker-api-url: {ORDOS_INTERNAL}
{tls}project-id: {json.dumps(FACTORY_PROJECT_ID)}
secrets-file: /run/factory/ordos.yaml
store:
  disk:
    path: data/store
driver:
  docker:
    network: {json.dumps(FACTORY_NETWORK)}
{oidc_settings("ordos", users, "ordos")}
""")
    extra = "https:\n  additional-hosts: [board]  # The name job containers use\n" if NATIVE_TLS else tls
    (SECRETS / "board/config.yaml").write_text(f"""# Written by the init service from .env; see the board's docs/configuration.md.
listen: 0.0.0.0:{BOARD_PORT}
api-url: {BOARD}
{extra}secrets-file: /run/factory/board.yaml
{oidc_settings("ordos-board", users, "board")}
""")


# --- HTTP -------------------------------------------------------------------

class Failure(Exception):
    def __init__(self, code, text):
        super().__init__(f"HTTP {code}: {text[:500]}")
        self.code = code


class Client:
    """JSON over HTTP, with the session cookie and CSRF token of ordos and the board.

    Calls go to internal addresses, possibly over plain HTTP, so the session
    cookie, marked Secure, is sent back by hand."""

    def __init__(self, base, cafile=None, headers=None):
        self.base = base
        handlers = []
        if cafile:
            handlers.append(urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=cafile)))
        self.opener = urllib.request.build_opener(*handlers)
        self.headers = dict(headers or {})
        self.cookies = {}
        self.etag = None

    def call(self, method, path, body=None, allow=(), headers=None, raw=None):
        data = raw if raw is not None else (None if body is None else json.dumps(body).encode())
        request = urllib.request.Request(self.base + path, data=data, method=method, headers={
            "Content-Type": "application/json", "Accept": "application/json",
            **self.headers, **(headers or {})})
        if self.cookies:
            request.add_header("Cookie", "; ".join(f"{k}={v}" for k, v in self.cookies.items()))
        try:
            with self.opener.open(request, timeout=60) as response:
                for header in response.headers.get_all("Set-Cookie") or []:
                    name, _, value = header.split(";", 1)[0].partition("=")
                    self.cookies[name.strip()] = value.strip()
                self.etag = response.headers.get("ETag")
                text = response.read()
                return json.loads(text) if text else None
        except urllib.error.HTTPError as error:
            if error.code in allow:
                return None
            raise Failure(error.code, f"{method} {self.base}{path}: {error.read().decode(errors='replace')}") from None


def wait(what, check, timeout=600):
    deadline = time.time() + timeout
    while True:
        try:
            if check():
                return
        except (OSError, Failure, ValueError):
            pass
        if time.time() > deadline:
            sys.exit(f"{what} did not become ready in {timeout} seconds")
        time.sleep(2)


def fetch_ca(base):
    """The generated root CA, read once without verification inside the Compose network."""
    if not NATIVE_TLS:
        with urllib.request.urlopen(base + "/api/v1/health", timeout=10):
            return ""
    context = ssl.create_default_context()
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    with urllib.request.urlopen(base + "/api/v1/ca", context=context, timeout=10) as response:
        return response.read().decode()


def session(base, public, cafile, field, password):
    client = Client(base + "/api/v1", cafile, {"Origin": public})
    login = client.call("POST", "/auth/login", {field: "admin", "password": password})
    client.headers["X-CSRF-Token"] = login["csrf"]
    return client


def role(client, name, permissions):
    client.call("PUT", f"/iam/roles/{name}?allowMissing=true", {"permissions": permissions})


def federation(client, body):
    current = client.call("GET", f"/federations/{body['id']}", allow=(404,))
    if current is None:
        client.call("POST", "/federations", body)
    elif any(current.get(key) != value for key, value in body.items()):
        client.call("PUT", f"/federations/{body['id']}", body, headers={"If-Match": client.etag})


def bind(client, principal, roles, *, replace=False):
    path = "/iam/bindings/principals/" + urllib.parse.quote(principal, safe="")
    current = client.call("GET", path, allow=(404,))
    if current is None:
        client.call("PUT", path + "?allowMissing=true", {"roles": roles}, headers={"If-None-Match": "*"})
    elif replace:
        if set(current["roles"]) != set(roles):
            client.call("PUT", path, {"roles": roles}, headers={"If-Match": client.etag})
    else:
        client.call("PATCH", path, {"add": roles})


def provision_users(client, app, users, password=None):
    for user in users:
        if app not in user:
            continue
        account = user[app]["account"]
        path = f"/iam/users/{account}"
        if client.call("GET", path, allow=(404,)) is None:
            client.call("POST", path, {"name": user["name"], "password": password or secrets.token_urlsafe(32)})
        bind(client, account, user[app]["roles"], replace=True)


# --- ordos ------------------------------------------------------------------

def setup_ordos(ordos, board_ca, users):
    provision_users(ordos, "ordos", users)
    role(ordos, "board-hook", [])
    # The board lists the intents' queued, running and paused runs on its Runs page.
    role(ordos, "board-reader", ["elements.list"])
    federation(ordos, {
        "id": "board", "name": "ordos-board", "issuer": BOARD, "audiences": [ORDOS],
        **({"caBundle": board_ca} if board_ca else {}), "attributes": [{"name": "issuer", "value": "{{iss}}"}],
        "subject": {"value": "{{sub}}"}, "enabled": True,
    })
    bind(ordos, f"fed:board:issuer:{BOARD}", ["board-hook", "board-reader"])
    # The setup's own service account, for the CLI.
    credentials = STATE / "ordos-credentials.json"
    if ordos.call("GET", "/iam/serviceAccounts/factory-setup", allow=(404,)) is None:
        ordos.call("POST", "/iam/serviceAccounts/factory-setup", {"name": "Factory setup"})
        credentials.unlink(missing_ok=True)
    bind(ordos, "sa:factory-setup", ["operator"])
    if not credentials.exists():
        created = ordos.call("POST", "/iam/serviceAccounts/factory-setup/keys", {"mode": "generate"})
        write_private(credentials, json.dumps(created["credentials"]))
    log("ordos: federation with the board, setup account")


def put_secret(ordos, key, value):
    ordos.call("PUT", f"/secrets/{key}?allowMissing=true", {"value": value})


def put_variable(ordos, name, value):
    ordos.call("PUT", f"/variables/{name}?allowMissing=true", {"value": value})


def cli(*args, check=True):
    env = {**os.environ, "ORDOS_SERVER": ORDOS, "ORDOS_CREDENTIALS": str(STATE / "ordos-credentials.json"),
           "HOME": "/tmp"}
    if NATIVE_TLS:
        env["ORDOS_CA_FILE"] = str(TRUST / "ordos-ca.pem")
    result = subprocess.run(["ordos", *args], env=env, capture_output=True, text=True)
    if check and result.returncode != 0:
        sys.exit(f"ordos {' '.join(args)} failed:\n{result.stdout}{result.stderr}")
    return result


def deploy_definitions():
    with tempfile.TemporaryDirectory() as directory:
        prices = Path(directory) / "prices.yaml"
        prices.write_text(json.dumps({"type": "prices", "models": {
            model: {"currency": "USD", "prices": price} for model, price in PRICES.items()}}))
        cli("config", "sync", str(prices))
    preview = cli("deploy", str(DEFINITIONS), "--replace", "--dry-run").stdout
    changes = [line.strip() for line in preview.splitlines()
               if line.split()[-1:] and line.split()[-1] in ("created", "updated", "removed", "sent")]
    if not changes:
        log("ordos: definitions unchanged")
        return
    result = cli("deploy", str(DEFINITIONS), "--name", "factory", "--replace", "--publish", "--rebase")
    published = [line.strip() for line in result.stdout.splitlines() if "published as" in line]
    log(f"ordos: definitions deployed, {len(changes)} change(s)" + "".join("\n  " + line for line in published))


# --- board ------------------------------------------------------------------

def setup_board(board, ordos_ca, password, users):
    role(board, "ordos-jobs", JOB_PERMISSIONS)
    federation(board, {
        "id": "ordos", "name": "ordos jobs", "issuer": ORDOS, "audiences": [BOARD],
        **({"caBundle": ordos_ca} if ordos_ca else {}), "attributes": [{"name": "issuer", "value": "{{iss}}"}],
        "subject": {"value": "{{workflow}}"}, "enabled": True,
    })
    bind(board, f"fed:ordos:issuer:{ORDOS}", ["ordos-jobs"])

    settings = board.call("GET", "/settings")
    wanted = {"idPrefix": "ROOMS", "ordosAddress": ORDOS}
    if any(settings.get(key) != value for key, value in wanted.items()):
        board.call("PUT", "/settings", {"uploadLimit": settings["uploadLimit"], **wanted, "version": settings["version"]})

    process = board.call("GET", "/process")
    keys = [state["key"] for state in STATES]
    if process["states"] != STATES:
        # Webhooks of the default process would block removing its states.
        for hook in board.call("GET", "/webhooks")["items"]:
            if hook["trigger"] in {state["key"] for state in process["states"]} - set(keys):
                board.call("DELETE", f"/webhooks/{hook['id']}")
        reassign = {state["key"]: "draft" for state in process["states"] if state["key"] not in keys}
        board.call("PUT", "/process", {"states": STATES, "reassign": reassign,
                                        "version": board.call("GET", "/settings")["version"]})

    existing = {hook["id"] for hook in board.call("GET", "/webhooks")["items"]}
    for hook in WEBHOOKS:
        body = {"id": hook["id"], "name": hook["name"], "trigger": hook["trigger"], "method": "POST",
                "endpoint": ORDOS + "/api/v1/hooks/board", "authentication": "federation", "audience": ORDOS,
                "body": json.dumps(hook["body"]), "enabled": True}
        if hook["id"] in existing:
            board.call("PUT", f"/webhooks/{hook['id']}", body)
        else:
            board.call("POST", "/webhooks", body)

    provision_users(board, "board", users, password)
    log("board: federation with ordos, ROOMS intents, process " + " → ".join(keys)
        + f", {len(WEBHOOKS)} webhooks, people " + ", ".join(u["board"]["account"] for u in users if "board" in u))


# --- Gitea ------------------------------------------------------------------

def gitea_basic(user, password):
    token = base64.b64encode(f"{user}:{password}".encode()).decode()
    return Client(GITEA_INTERNAL + "/api/v1", headers={"Authorization": "Basic " + token})


def gitea_user(admin, login, name, password):
    if admin.call("GET", f"/users/{login}", allow=(404,)) is None:
        admin.call("POST", "/admin/users", {"username": login, "full_name": name, "email": f"{login}@rooms.localhost",
                                             "password": password, "must_change_password": False})


def setup_gitea(password, people):
    admin = gitea_basic(GITEA_ADMIN, password)
    wait("Gitea", lambda: admin.call("GET", "/user"), timeout=300)
    gitea_user(admin, BOT, "Factory", password)
    for login, name in people:
        gitea_user(admin, login, name, password)

    token_file = STATE / "gitea-token"
    bot = gitea_basic(BOT, password)
    token = read(token_file) if token_file.exists() else ""
    if token:
        check = Client(GITEA_INTERNAL + "/api/v1", headers={"Authorization": "token " + token})
        if check.call("GET", "/user", allow=(401, 403)) is None:
            token = ""
    if not token:
        name = f"ordos-{int(time.time())}"
        created = bot.call("POST", f"/users/{BOT}/tokens", {
            "name": name, "scopes": ["write:repository", "write:issue", "read:user"]})
        token = created["sha1"]
        write_private(token_file, token + "\n")

    if bot.call("GET", f"/repos/{BOT}/{REPOSITORY}", allow=(404,)) is None:
        bot.call("POST", "/user/repos", {"name": REPOSITORY, "description": "Rooms, the meeting-room booking app the factory develops",
                                         "private": False, "default_branch": "main"})
    bot.call("PATCH", f"/repos/{BOT}/{REPOSITORY}", {
        "allow_merge_commits": True, "allow_rebase": True, "allow_squash_merge": True,
        "default_delete_branch_after_merge": True, "default_merge_style": "merge"})
    for login, _ in people:
        bot.call("PUT", f"/repos/{BOT}/{REPOSITORY}/collaborators/{login}", {"permission": "write"})

    branches = bot.call("GET", f"/repos/{BOT}/{REPOSITORY}/branches") or []
    if not any(branch["name"] == "main" for branch in branches):
        seed_repository(token)

    hook_secret_file = STATE / "gitea-hook-secret"
    if not hook_secret_file.exists():
        write_private(hook_secret_file, secrets.token_hex(24) + "\n")
    hook_secret = read(hook_secret_file)
    url = ORDOS_INTERNAL + "/api/v1/hooks/gitea"
    body = {"type": "gitea", "active": True, "branch_filter": "*",
            "events": ["pull_request_comment", "pull_request_review_comment"],
            "config": {"url": url, "content_type": "json", "secret": hook_secret}}
    hooks = bot.call("GET", f"/repos/{BOT}/{REPOSITORY}/hooks") or []
    found = [hook for hook in hooks if hook["config"].get("url") == url]
    if found:
        bot.call("PATCH", f"/repos/{BOT}/{REPOSITORY}/hooks/{found[0]['id']}", body)
    else:
        bot.call("POST", f"/repos/{BOT}/{REPOSITORY}/hooks", body)
    log(f"Gitea: users {BOT}, " + ", ".join(login for login, _ in people) + f"; repository {BOT}/{REPOSITORY}; webhook to ordos")
    return token, hook_secret


def seed_repository(token):
    """Push the example's app/ as the first commit of main."""
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory) / "rooms"
        shutil.copytree(APP, work, ignore=shutil.ignore_patterns("node_modules", "dist", "bin", "tmp", "out"))
        basic = base64.b64encode(f"{BOT}:{token}".encode()).decode()
        git = ["git", "-C", str(work), "-c", "user.name=Factory", "-c", f"user.email={BOT}@rooms.localhost",
               "-c", f"http.extraHeader=Authorization: Basic {basic}"]
        for args in (["init", "-q", "-b", "main"], ["add", "-A"], ["commit", "-q", "-m", "Start Rooms"],
                     ["push", "-q", f"{GITEA_INTERNAL}/{BOT}/{REPOSITORY}.git", "main"]):
            subprocess.run(git + args, check=True, capture_output=True)
    log(f"Gitea: {BOT}/{REPOSITORY} seeded with the Rooms app")


# --- setup ------------------------------------------------------------------

def setup(users):
    people = [(u["login"], u["name"]) for u in users if u.get("gitea")]
    password = read(STATE / "password")
    openrouter = os.environ.get("OPENROUTER_API_KEY", "").strip()
    if not openrouter:
        sys.exit("OPENROUTER_API_KEY is empty: set it in .env")
    # Jobs read the secret whether it is set or not; none selects OpenRouter.
    claude_token = os.environ.get("CLAUDE_CODE_OAUTH_TOKEN", "").strip() or "none"

    log("Waiting for ordos, identity and the board")
    identity = Client(ISSUER, str(SECRETS / "ordos/identity-ca.pem"))
    wait("ordos-identity", lambda: identity.call(
        "GET", "/.well-known/openid-configuration").get("issuer") == ISSUER)
    wait("ordos", lambda: fetch_ca(ORDOS_INTERNAL) is not None)
    wait("ordos-board", lambda: fetch_ca(BOARD_INTERNAL) is not None)
    TRUST.mkdir(parents=True, exist_ok=True)
    ordos_ca, board_ca = fetch_ca(ORDOS_INTERNAL), fetch_ca(BOARD_INTERNAL)
    # The board and Gitea trust the files of this directory (SSL_CERT_DIR).
    for name, pem in (("ordos-ca.pem", ordos_ca), ("board-ca.pem", board_ca)):
        if pem:
            (TRUST / name).write_text(pem)
            (TRUST / name).chmod(0o644)
        else:
            (TRUST / name).unlink(missing_ok=True)
    ordos_cafile = str(TRUST / "ordos-ca.pem") if ordos_ca else None
    board_cafile = str(TRUST / "board-ca.pem") if board_ca else None

    ordos = session(ORDOS_INTERNAL, ORDOS, ordos_cafile, "id", password)
    board = session(BOARD_INTERNAL, BOARD, board_cafile, "account", password)
    setup_ordos(ordos, board_ca, users)
    setup_board(board, ordos_ca, password, users)
    gitea_token, hook_secret = setup_gitea(password, people)

    put_secret(ordos, "openrouter-api-key", openrouter)
    put_secret(ordos, "claude-code-oauth-token", claude_token)
    put_secret(ordos, "gitea-token", gitea_token)
    put_secret(ordos, "gitea-hook", hook_secret)
    variables = {
        "board-url": BOARD, "board-api": BOARD_INTERNAL, "ordos-board-ca": board_ca,
        "app-url": ROOMS, "app-api": ROOMS_INTERNAL, "forge-url": GITEA, "forge-api": GITEA_INTERNAL,
    }
    for name, value in variables.items():
        put_variable(ordos, name, value)
    log("ordos: secrets openrouter-api-key, claude-code-oauth-token, gitea-token, gitea-hook; variables " + ", ".join(variables))

    deploy_definitions()
    marker = STATE / "knowledge-started"
    if not marker.exists():
        cli("run", "start", "knowledge", "--element", "repository", "--id", REPOSITORY)
        marker.write_text("")
        log("ordos: knowledge run started (publishes the Rooms guide to the knowledge)")

    log(f"""
The factory is ready.

  ordos-board  {BOARD}   OpenID Connect for {", ".join(u["login"] for u in users if "board" in u)}, admin via API
  ordos        {ORDOS}   OpenID Connect for {", ".join(u["login"] for u in users if "ordos" in u)}, admin via API
  identity     {ISSUER}/.well-known/openid-configuration
  Gitea        {GITEA}    sign in as {", ".join([login for login, _ in people] + [GITEA_ADMIN])}; repository {GITEA}/{BOT}/{REPOSITORY}
  Rooms        {ROOMS}   deployed from main within a few minutes; accounts in AGENTS.md

  ordos, identity, board and Gitea password: {password}
  Rooms demonstration password: {DEFAULT_PASSWORD}

""" + ("""ordos, identity and the board use their own certificate authorities: accept the browser
warning, or trust their CA certificates (see README.md).""" if NATIVE_TLS else ""))


if __name__ == "__main__":
    command = sys.argv[1] if len(sys.argv) > 1 else ""
    try:
        users = load_users(Path(__file__).with_name("users.yaml"))
        if command == "init":
            init(users)
        elif command == "setup":
            setup(users)
        else:
            sys.exit(__doc__)
    except Failure as failure:
        sys.exit(f"setup failed: {failure}")
    except (ValueError, yaml.YAMLError) as error:
        sys.exit(f"Invalid Factory configuration: {error}")
