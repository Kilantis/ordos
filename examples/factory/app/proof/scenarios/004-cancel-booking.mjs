import { expect, workday } from "../lib.mjs";

export default {
  id: "cancel-booking",
  title: "An employee cancels a booking and frees the slot",
  intents: [],
  async run(p) {
    const day = workday(1);
    const mine = await p.api("List Alice's bookings", "GET", "/api/bookings", undefined, "alice");
    const debrief = mine.body.find((b) => b.title === "Hiring debrief");
    const foreign = await p.api("Ben tries to cancel Alice's hiring debrief", "POST", `/api/bookings/${debrief.id}/cancel`, undefined, "ben");
    await p.check("Only the person who booked, or facilities, can cancel", async () => expect(foreign.status).toBe(403));

    await p.step("Open Rooms", (page) => page.goto("/"));
    await p.step("Sign in as Alice Martin (login alice)", (page) => p.login(page, "alice"));
    await p.step("Open My bookings", (page) => page.getByRole("button", { name: "My bookings" }).click());
    await p.check("The one-to-one with Ben is confirmed", async (page) =>
      expect(page.getByRole("row", { name: /One-to-one with Ben/ })).toContainText("Confirmed"));
    await p.step("Cancel the one-to-one with Ben", (page) =>
      page.getByRole("row", { name: /One-to-one with Ben/ }).getByRole("button", { name: "Cancel" }).click());
    await p.check("The booking is cancelled and can't be cancelled again", async (page) => {
      await expect(page.getByTestId("toast")).toContainText("Booking cancelled: Aurora");
      const row = page.getByRole("row", { name: /One-to-one with Ben/ });
      await expect(row).toContainText("Cancelled");
      await expect(row.getByRole("button", { name: "Cancel" })).toHaveCount(0);
    });
    await p.step(`Show the schedule of ${day}`, async (page) => {
      await page.getByRole("button", { name: "Schedule" }).click();
      await page.getByLabel("Day").fill(day);
    });
    await p.check("Aurora is free again from 10:00 to 11:00", async (page) => {
      await expect(page.getByRole("row", { name: /Aurora/ })).not.toContainText("One-to-one with Ben");
    });
  },
};
