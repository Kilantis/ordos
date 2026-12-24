"""Run with python3 -m unittest test_users in the Factory setup image."""

import unittest
from pathlib import Path
from unittest.mock import Mock, call

import yaml

import setup


class FactoryUsersTest(unittest.TestCase):
    def setUp(self):
        self.path = Path(__file__).parent.parent / "users.yaml"
        self.users = setup.load_users(self.path)

    def test_application_mappings(self):
        for app, expected in (
            ("ordos", {"alice": "oidc-alice", "clara": "oidc-clara", "david": "oidc-david"}),
            ("board", {"alice": "alice", "ben": "ben", "david": "david"}),
        ):
            settings = yaml.safe_load(setup.oidc_settings(app, self.users, app))
            subjects = {u["subject"]: expected[u["login"]] for u in self.users if u["login"] in expected}
            self.assertEqual(settings["oidc"]["users"], subjects)
        self.assertEqual([u["login"] for u in self.users if u.get("gitea")], ["alice", "ben"])

    def test_invalid_entries(self):
        alice = self.users[0]
        for change in (
            {"login": "Ben"}, {"subject": self.users[1]["subject"]}, {"subject": "bad"},
            {"board": {"account": "ben", "roles": ["editor"]}},
            {"board": {"account": "admin", "roles": ["editor"]}},
            {"ordos": {"account": "../alice", "roles": ["user"]}},
            {"ordos": {"account": "alice", "roles": []}},
            {"gitea": "false"}, {"bord": {}},
        ):
            with self.subTest(change=change), self.assertRaises(ValueError):
                path = Mock()
                path.read_text.return_value = yaml.safe_dump({"users": [alice | change, *self.users[1:]]})
                setup.load_users(path)

    def test_duplicate_keys(self):
        path = Mock()
        path.read_text.return_value = self.path.read_text().replace("roles: [admin]", "roles: [reader]\n      roles: [admin]")
        with self.assertRaisesRegex(ValueError, "duplicate key"):
            setup.load_users(path)

    def test_replace_only_direct_roles_for_listed_accounts(self):
        david = next(u for u in self.users if u["login"] == "david")
        for app, account, role in (("ordos", "oidc-david", "operator"), ("board", "david", "admin")):
            client = Mock(etag='"revision"')
            client.call.side_effect = [{"id": account}, {"roles": [role, "extra"]}, None]
            setup.provision_users(client, app, [david])
            path = "/iam/bindings/principals/" + account
            self.assertEqual(client.call.call_args_list, [
                call("GET", "/iam/users/" + account, allow=(404,)),
                call("GET", path, allow=(404,)),
                call("PUT", path, {"roles": [role]}, headers={"If-Match": '"revision"'}),
            ])
