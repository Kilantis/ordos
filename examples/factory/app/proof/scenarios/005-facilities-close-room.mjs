import { expect, workday } from "../lib.mjs";

export default {
  id: "facilities-close-room",
  title: "Facilities close a room, which can no longer be booked",
  intents: [],
  async run(p) {
    const day = workday(1);
    const rooms = await p.api("List the rooms", "GET", "/api/rooms", undefined, "alice");
    const cedar = rooms.body.find((r) => r.name === "Cedar");
    const employee = await p.api("Alice tries to close Cedar", "PUT", `/api/rooms/${cedar.id}`, { ...cedar, closed: true }, "alice");
    await p.check("Only facilities manage rooms", async () => expect(employee.status).toBe(403));

    await p.step("Open Rooms", (page) => page.goto("/"));
    await p.step("Sign in as Sam Rivera, facilities (login sam)", (page) => p.login(page, "sam"));
    await p.step("Open Manage rooms", (page) => page.getByRole("button", { name: "Manage rooms" }).click());
    await p.check("Cedar is open", async (page) => expect(page.getByRole("row", { name: /Cedar/ })).toContainText("Open"));
    await p.step("Close Cedar", (page) =>
      page.getByRole("row", { name: /Cedar/ }).getByRole("button", { name: "Close" }).click());
    await p.check("Cedar is closed", async (page) => {
      await expect(page.getByTestId("toast")).toHaveText("Cedar is closed.");
      await expect(page.getByRole("row", { name: /Cedar/ })).toContainText("Closed");
      await expect(page.getByRole("row", { name: /Cedar/ }).getByRole("button", { name: "Reopen" })).toBeVisible();
    });
    await p.step(`Show the schedule of ${day}`, async (page) => {
      await page.getByRole("button", { name: "Schedule" }).click();
      await page.getByLabel("Day").fill(day);
    });
    await p.check("Cedar shows as closed, keeps its booking and offers no Book button", async (page) => {
      const row = page.getByRole("row", { name: /Cedar/ });
      await expect(row).toContainText("Closed");
      await expect(row).toContainText("Product demo rehearsal");
      await expect(row.getByRole("button", { name: "Book" })).toHaveCount(0);
    });
    const refused = await p.api("Alice tries to book Cedar through the API", "POST", "/api/bookings",
      { roomId: cedar.id, date: day, start: "16:00", end: "17:00", title: "Board prep", attendees: 4 }, "alice");
    await p.check("The API refuses a booking in a closed room", async () => {
      expect(refused.status).toBe(422);
      expect(refused.body.error).toBe("room_closed");
    });
  },
};
