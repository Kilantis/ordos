#!/usr/bin/env python3
"""Gitea helper for jobs. FORGE_API is Gitea's address for API and Git calls,
FORGE_URL its public address (the links people open), FORGE_OWNER the owner of
the repositories and FORGE_TOKEN an access token of the factory's account.

Commands:
  clone REPO DIR [BRANCH]          clone REPO into DIR; check out BRANCH when it exists and
                                   merge main into it, otherwise create it from main
  push DIR BRANCH                  push BRANCH from DIR, replacing the remote one
  pull-request REPO BRANCH FILE    create or update the pull request of BRANCH to main;
                                   FILE is JSON {title, description}; prints {repo, number, url}
  pull-requests REPO BRANCH        print the pull requests of BRANCH as JSON
                                   [{repo, number, state, url, title}], newest first;
                                   state is open, merged or closed
  review-notes REPO NUMBER         print what people wrote and changed on a pull request,
                                   as Markdown: the comments, the reviews and their line
                                   comments, and the commits not made by the factory
                                   (GIT_AUTHOR_EMAIL), with the diff of each
  comment REPO NUMBER FILE         comment FILE's Markdown on a pull request
  merge REPO BRANCH                update the open pull request of BRANCH with main when it is
                                   behind (rebase), merge it, and print {number, url, sha};
                                   when it is merged already, print the same; exit 3 when it
                                   conflicts with main, 4 when there is no pull request
"""
import base64
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

API = os.environ["FORGE_API"].rstrip("/")
PUBLIC = os.environ.get("FORGE_URL", API).rstrip("/")
OWNER = os.environ["FORGE_OWNER"]
TOKEN = os.environ["FORGE_TOKEN"]
FACTORY_EMAIL = os.environ.get("GIT_AUTHOR_EMAIL", "factory@rooms.localhost")


class Refused(Exception):
    def __init__(self, code, text):
        super().__init__(text)
        self.code = code


def api(method, path, body=None, allow=(), raw=False):
    request = urllib.request.Request(
        f"{API}/api/v1{path}", method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={"Authorization": f"token {TOKEN}", "Content-Type": "application/json", "Accept": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            data = response.read()
            if raw:
                return data.decode(errors="replace")
            return json.loads(data) if data.strip() else None
    except urllib.error.HTTPError as error:
        text = error.read().decode(errors="replace")[:400]
        if error.code in allow:
            raise Refused(error.code, text)
        sys.exit(f"gitea {method} {path}: HTTP {error.code} {text}")


def repo_path(repo):
    return f"/repos/{OWNER}/{urllib.parse.quote(repo)}"


def git(*args, cwd=None):
    basic = base64.b64encode(f"factory:{TOKEN}".encode()).decode()
    result = subprocess.run(["git", "-c", f"http.extraHeader=Authorization: Basic {basic}", *args],
                            cwd=cwd, capture_output=True, text=True)
    if result.returncode != 0:
        sys.exit(f"git {args[0]} failed: {result.stderr.strip()}")
    return result.stdout


def remote(repo):
    return f"{API}/{OWNER}/{repo}.git"


def public_url(pr):
    """The pull request's address for people: Gitea's own link, on its public address."""
    return f"{PUBLIC}/{OWNER}/{pr['base']['repo']['name']}/pulls/{pr['number']}"


def state(pr):
    return "merged" if pr.get("merged") else pr["state"]


def pulls(repo, branch, which="all"):
    found, page = [], 1
    while True:
        batch = api("GET", f"{repo_path(repo)}/pulls?state={which}&sort=newest&limit=50&page={page}") or []
        # Once the branch is deleted, Gitea keeps its name only in the label.
        found += [pr for pr in batch if branch in (pr["head"]["ref"], pr["head"].get("label"))]
        if len(batch) < 50:
            return found
        page += 1


def clone(repo, directory, branch=None):
    git("clone", "-q", remote(repo), directory)
    git("config", "user.name", os.environ.get("GIT_AUTHOR_NAME", "Factory"), cwd=directory)
    git("config", "user.email", FACTORY_EMAIL, cwd=directory)
    if branch:
        exists = git("ls-remote", "--heads", "origin", branch, cwd=directory).strip()
        if exists:
            git("checkout", "-q", branch, cwd=directory)
            # Bring the branch up to date with main; on a conflict, leave it as it was.
            merged = subprocess.run(["git", "merge", "-q", "--no-edit", "origin/main"], cwd=directory,
                                    capture_output=True, text=True)
            if merged.returncode != 0:
                subprocess.run(["git", "merge", "--abort"], cwd=directory, capture_output=True)
                print(f"{repo}: {branch} conflicts with main; left unmerged", file=sys.stderr)
        else:
            git("checkout", "-q", "-b", branch, cwd=directory)


def push(directory, branch):
    git("push", "-q", "--force", "origin", f"HEAD:refs/heads/{branch}", cwd=directory)


def pull_request(repo, branch, description_file):
    with open(description_file) as file:
        content = json.load(file)
    body = {"title": content["title"], "body": content["description"]}
    found = pulls(repo, branch, "open")
    if found:
        pr = api("PATCH", f"{repo_path(repo)}/pulls/{found[0]['number']}", body)
    else:
        pr = api("POST", f"{repo_path(repo)}/pulls", {**body, "head": branch, "base": "main"})
    print(json.dumps({"repo": repo, "number": pr["number"], "url": public_url(pr)}))


def pull_requests(repo, branch):
    print(json.dumps([{"repo": repo, "number": pr["number"], "state": state(pr), "url": public_url(pr),
                       "title": pr["title"]} for pr in pulls(repo, branch)]))


def review_notes(repo, number):
    base = repo_path(repo)
    out = []
    for comment in api("GET", f"{base}/issues/{number}/comments?limit=100") or []:
        out.append((comment["created_at"], f"- Comment by {comment['user']['login']}: {comment['body'].strip()}"))
    for review in api("GET", f"{base}/pulls/{number}/reviews?limit=100") or []:
        if review.get("body", "").strip():
            out.append((review["submitted_at"], f"- Review ({review['state']}) by {review['user']['login']}: {review['body'].strip()}"))
        for line in api("GET", f"{base}/pulls/{number}/reviews/{review['id']}/comments") or []:
            place = f" on {line['path']}:{line.get('position') or line.get('original_position')}"
            out.append((line["created_at"], f"- Comment by {line['user']['login']}{place}: {line['body'].strip()}"))
    out = [text for _, text in sorted(out)]
    for commit in api("GET", f"{base}/pulls/{number}/commits?limit=100") or []:
        author = commit["commit"]["author"]
        if author.get("email") == FACTORY_EMAIL:
            continue
        diff = api("GET", f"{base}/git/commits/{commit['sha']}.diff", raw=True)
        title = commit["commit"]["message"].splitlines()[0]
        out.append(f"- Commit by {author.get('name')}: {title}\n\n```diff\n{diff[:6000]}\n```")
    print("\n".join(out) if out else "No comments or commits from people.")


def comment(repo, number, file):
    with open(file) as f:
        api("POST", f"{repo_path(repo)}/issues/{number}/comments", {"body": f.read()})


def merged_result(pr):
    return {"number": pr["number"], "url": public_url(pr), "sha": pr.get("merge_commit_sha") or pr["head"]["sha"]}


def merge(repo, branch):
    found = pulls(repo, branch, "open")
    if not found:
        # A retried delivery: the pull request is merged already.
        merged = [pr for pr in pulls(repo, branch, "closed") if pr.get("merged")]
        if merged:
            print(json.dumps(merged_result(merged[0])))
            return
        print(f"no open pull request for {branch}", file=sys.stderr)
        sys.exit(4)
    number = found[0]["number"]
    base = f"{repo_path(repo)}/pulls/{number}"
    main_head = api("GET", f"{repo_path(repo)}/branches/main")["commit"]["id"]
    pr = api("GET", base)
    if pr.get("merge_base") != main_head:
        try:
            api("POST", f"{base}/update?style=rebase", allow=(409, 422))
        except Refused as refused:
            print(f"Gitea could not update the branch with main: {refused}", file=sys.stderr)
            sys.exit(3)
    # Gitea checks mergeability in the background after each change.
    for _ in range(60):
        pr = api("GET", base)
        if pr.get("mergeable"):
            break
        time.sleep(2)
    else:
        print("the pull request conflicts with main", file=sys.stderr)
        sys.exit(3)
    try:
        api("POST", f"{base}/merge", {"Do": "merge", "delete_branch_after_merge": True}, allow=(405, 409, 422))
    except Refused as refused:
        print(f"Gitea refused the merge: {refused}", file=sys.stderr)
        sys.exit(3)
    print(json.dumps(merged_result(api("GET", base))))


def main(args):
    command = args.pop(0) if args else ""
    commands = {"clone": clone, "push": push, "pull-request": pull_request, "pull-requests": pull_requests,
                "review-notes": review_notes, "comment": comment, "merge": merge}
    if command not in commands:
        sys.exit(__doc__)
    commands[command](*args)


if __name__ == "__main__":
    main(sys.argv[1:])
