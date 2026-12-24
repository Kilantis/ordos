# Factory users and OIDC access

Edit [users.yaml](../examples/factory/users.yaml) to add a demo login or change
its access. The [Factory setup script](../examples/factory/setup/setup.py)
reads this file during both initialization and provisioning. Keep passwords,
client secrets and signing keys out of it.

## From login to permissions

Identity authenticates a person. Each application checks the configured issuer,
reads the subject (`sub`) from the verified ID token and looks up that subject
in its own `oidc.users` mapping. The value identifies an existing, enabled local
account. That account's local IAM bindings determine its permissions. A login
never creates an account. Groups and roles stay in each application.

| Identity login | Ordos account and role | Board account and role | Gitea repository access |
| --- | --- | --- | --- |
| alice | `oidc-alice` · viewer | `alice` · editor | Write |
| ben | Denied | `ben` · editor | Write |
| clara | `oidc-clara` · viewer | Denied | None |
| david | `oidc-david` · operator | `david` · admin | None |

For example, David signs in once. Both clients receive the same subject from
Factory Identity. The generated Ordos configuration contains this mapping.

```yaml
oidc:
  users:
    "a1b2c3d4-1234-4567-89ab-123456789abc": oidc-david
```

Board maps the same key to `david`. The two accounts have separate sessions
and permissions. The local `admin` accounts remain available through the API
for setup and recovery. Their IDs are reserved.

## Add a user

Generate a UUID once with `python3 -c 'import uuid; print(uuid.uuid4())'`.
Append a list item under the existing `users:` key, replacing the example UUID
with the generated value.

```yaml
  - login: emma
    name: Emma Taylor
    subject: 2f79444e-6ed6-46ce-b3b4-9a41bcb314bf
    ordos:
      account: oidc-emma
      roles: [user]
    board:
      account: emma
      roles: [reader]
    gitea: false
```

- Keep the subject stable when renaming a login. Never recycle a subject or
  point it at someone else's account. The name initializes new local accounts.
- Omit `board` or `ordos` to leave that application out. Keep at least one
  mapping for each OIDC client. Account IDs must be unique within an application.
- Use letters, digits, dots, underscores or hyphens for identifiers. Start
  with a letter or digit. Supply at least one distinct role per application.
- Set `gitea: true` only for people who need a separate Gitea account and
  write access to `factory/rooms`. The default is false. Rooms has its own users.

## Choose roles

| Application | Read | Contribute | Administer |
| --- | --- | --- | --- |
| Ordos | `viewer` | `user` starts runs and publishes definitions | `operator` has all permissions |
| Board | `reader` | `editor` moves work and joins discussions | `admin` manages the project and identities |

Custom roles must already exist in the target application. For every listed
account, `setup` creates a missing user and applies the **complete list of
direct roles**. Changing `[operator]` to `[viewer]` removes the operator grant.
Manual direct grants absent from the file are removed on the next setup.
Group memberships, service accounts and federations are managed separately.

To inspect the assignments with an authorized API session, request
`GET /api/v1/iam/bindings/principals/oidc-david` on Ordos or
`GET /api/v1/iam/bindings/principals/david` on Board. The setup client uses
a conditional PUT with the binding's ETag for replacements. See the
[IAM API](api.md) and [Ordos roles](security.md).

## Apply and verify

Run commands in `examples/factory`. For a new installation follow the
[Factory start instructions](../examples/factory/README.md#start).
When upgrading an older Factory, rebuild the setup image once to install
the YAML reader and recreate the containers with their new file mounts.

```sh
docker compose up -d --build
docker compose logs -f setup
```

For subsequent changes to logins, subjects or account mappings, keep the
existing volumes and run the following commands in order. Stop if a command
fails. Restarting Identity clears its in-memory SSO sessions.

```sh
docker compose run --rm --no-deps init
docker compose restart identity ordos board
docker compose run --rm --no-deps setup
```

For changes to roles alone, run only the last command. The setup service also
refreshes the Factory project and its integrations. Its output includes the
shared demo password. Keep that output private. The password is persisted on
first initialization and shared by all Identity users, including David.
Use this setup only in an isolated demo environment.

Open [Ordos](https://ordos.localhost:8444/sign-in) in a private window, choose
**Login** and enter `david` and the Factory password. Open
[Board](https://board.localhost:8443/sign-in) in the same window and choose
**Login**. SSO should open the Board session without another password prompt.
Use a fresh private window for each row in the table.

## Withdraw access

Removing a mapping prevents future OIDC sign-ins after the configuration is
reloaded. It leaves the local account, its grants and any existing local
sessions intact. For immediate withdrawal, disable the account in each
affected application and revoke its sessions. Review group grants and local
API access as well. Removing `gitea: true` stops provisioning that account.
Revoke existing Gitea access separately.
