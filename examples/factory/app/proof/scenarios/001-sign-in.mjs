import { expect } from "../lib.mjs";

export default {
  id: "sign-in",
  title: "Each person signs in with a login and a password",
  intents: [],
  async run(p) {
    const anonymous = await p.api("Read the rooms without a session", "GET", "/api/rooms", undefined, "");
    await p.check("The API refuses access without a session", async () => expect(anonymous.status).toBe(401));

    await p.step("Open Rooms", (page) => page.goto("/"));
    await p.check("The sign-in page asks for a login and a password and lists the demonstration accounts", async (page) => {
      await expect(page.getByLabel("Login")).toBeVisible();
      await expect(page.getByLabel("Password")).toBeVisible();
      const accounts = page.getByRole("region", { name: "Demonstration accounts" });
      await expect(accounts.getByRole("button", { name: "sam" })).toBeVisible();
      await expect(accounts).toContainText("demo12345678");
    });
    await p.step("Sign in as alice with a wrong password", (page) => p.login(page, "alice", "wrong-password"));
    await p.check("Sign-in is refused with a message", async (page) => {
      await expect(page.getByRole("alert")).toHaveText("Wrong login or password.");
      await expect(page.getByRole("button", { name: "Sign out" })).toHaveCount(0);
    });
    await p.step("Sign in as alice with the right password", (page) => p.login(page, "alice"));
    await p.check("Alice Martin sees the day's schedule of the rooms", async (page) => {
      await expect(page.getByTestId("current-user")).toHaveText("Alice Martin");
      await expect(page.getByRole("row", { name: /Birch/ })).toBeVisible();
      await expect(page.getByRole("button", { name: "Manage rooms" })).toHaveCount(0);
    });
    await p.step("Reload the page", (page) => page.reload());
    await p.check("The session is kept", async (page) => expect(page.getByTestId("current-user")).toHaveText("Alice Martin"));
    await p.step("Sign out", (page) => page.getByRole("button", { name: "Sign out" }).click());
    await p.check("The sign-in page is back", async (page) => expect(page.getByRole("button", { name: "Sign in" })).toBeVisible());
    await p.step("Reload the page", (page) => page.reload());
    await p.check("The session is closed", async (page) => expect(page.getByLabel("Login")).toBeVisible());
  },
};
