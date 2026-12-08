import { expect, workday } from "../lib.mjs";

export default {
  id: "overlap-refused",
  title: "A booking that overlaps another one in the same room is refused",
  intents: [],
  async run(p) {
    const day = workday(1);
    await p.step("Open Rooms", (page) => page.goto("/"));
    await p.step("Sign in as Alice Martin (login alice)", (page) => p.login(page, "alice"));
    await p.step(`Show the schedule of ${day}`, (page) => page.getByLabel("Day").fill(day));
    await p.check("Birch is booked from 09:00 to 10:00 for the weekly planning", async (page) =>
      expect(page.getByRole("row", { name: /Birch/ })).toContainText("09:00–10:00 Weekly planning"));
    await p.step("Try to book Birch from 09:30 to 10:30", async (page) => {
      await page.getByRole("row", { name: /Birch/ }).getByRole("button", { name: "Book" }).click();
      const form = page.getByRole("form", { name: "New booking" });
      await form.getByLabel("Start", { exact: true }).selectOption("09:30");
      await form.getByLabel("End", { exact: true }).selectOption("10:30");
      await form.getByLabel("Title").fill("Team sync");
      await form.getByLabel("Attendees").fill("4");
      await form.getByRole("button", { name: "Book room" }).click();
    });
    await p.check("The booking is refused and says which slot is taken", async (page) => {
      await expect(page.getByRole("form", { name: "New booking" }).getByRole("alert"))
        .toHaveText("Birch is already booked from 09:00 to 10:00.");
      await expect(page.getByRole("row", { name: /Birch/ }).locator(".slot")).toHaveCount(1);
    });

    p.as("ben");
    const rooms = await p.api("List the rooms", "GET", "/api/rooms");
    const birch = rooms.body.find((r) => r.name === "Birch").id;
    const overlap = await p.api("Book Birch from 09:45 to 10:15 through the API", "POST", "/api/bookings",
      { roomId: birch, date: day, start: "09:45", end: "10:15", title: "Quick check", attendees: 2 });
    await p.check("The API answers 409 overlap", async () => {
      expect(overlap.status).toBe(409);
      expect(overlap.body.error).toBe("overlap");
    });
    const adjacent = await p.api("Book Birch from 10:00 to 10:30, right after the planning", "POST", "/api/bookings",
      { roomId: birch, date: day, start: "10:00", end: "10:30", title: "Quick check", attendees: 2 });
    await p.check("A slot that starts when the other one ends is accepted", async () => expect(adjacent.status).toBe(201));
  },
};
