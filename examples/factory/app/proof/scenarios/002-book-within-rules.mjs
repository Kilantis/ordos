import { expect, workday } from "../lib.mjs";

export default {
  id: "book-within-rules",
  title: "An employee books a free slot within the rules",
  intents: [],
  async run(p) {
    const day = workday(1);
    await p.step("Open Rooms", (page) => page.goto("/"));
    await p.step("Sign in as Alice Martin (login alice)", (page) => p.login(page, "alice"));
    await p.step(`Show the schedule of the next working day, ${day}`, (page) => page.getByLabel("Day").fill(day));
    await p.check("Aurora is booked from 10:00 to 11:00 and free in the afternoon", async (page) => {
      const aurora = page.getByRole("row", { name: /Aurora/ });
      await expect(aurora).toContainText("10:00–11:00");
      await expect(aurora.locator(".slot")).toHaveCount(1);
    });
    await p.step("Open the booking form on Aurora", (page) =>
      page.getByRole("row", { name: /Aurora/ }).getByRole("button", { name: "Book" }).click());
    await p.step("Book 13:00 to 14:00 for a design review with 3 attendees", async (page) => {
      const form = page.getByRole("form", { name: "New booking" });
      await expect(form.getByLabel("Room")).toHaveValue(/\d+/);
      await form.getByLabel("Start", { exact: true }).selectOption("13:00");
      await form.getByLabel("End", { exact: true }).selectOption("14:00");
      await form.getByLabel("Title").fill("Design review");
      await form.getByLabel("Attendees").fill("3");
      await form.getByRole("button", { name: "Book room" }).click();
    });
    await p.check("The booking is confirmed and shows on Aurora's timeline", async (page) => {
      await expect(page.getByTestId("toast")).toContainText("Booking confirmed: Aurora");
      await expect(page.getByRole("row", { name: /Aurora/ })).toContainText("13:00–14:00 Design review");
    });
    await p.step("Open My bookings", (page) => page.getByRole("button", { name: "My bookings" }).click());
    await p.check("The design review is listed as confirmed", async (page) => {
      const row = page.getByRole("row", { name: /Design review/ });
      await expect(row).toContainText("13:00–14:00");
      await expect(row).toContainText("Confirmed");
    });
  },
};
