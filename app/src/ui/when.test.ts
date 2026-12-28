// @vitest-environment node
import { expect, test } from "vitest";
import { amount, dayAndTime, lasted, onDay } from "./when.ts";

test("writes how long something took in two units", () => {
  const from = "2026-01-01T00:00:00Z";
  expect(
    [
      "00:00:00",
      "00:00:48",
      "00:01:12",
      "00:59:59",
      "01:00:00",
      "15:05:09",
    ].map((at) => lasted(from, `2026-01-01T${at}Z`)),
  ).toEqual(["<1s", "48s", "1m 12s", "59m 59s", "1h 0m", "15h 5m"]);
});

test("writes a number of tokens in a few characters", () => {
  expect(
    [
      920, 1000, 18_400, 258_000, 999_949, 999_950, 1_240_000, 43_489_300_000,
    ].map(amount),
  ).toEqual(["920", "1k", "18.4k", "258k", "999.9k", "1M", "1.2M", "43.5B"]);
});

test("writes the day of something, with the year if it was another", () => {
  const now = new Date(2026, 0, 3, 9);
  const at = (...day: [number, number, number]) =>
    onDay(new Date(...day, 23, 30).toISOString(), now);
  expect([
    at(2026, 0, 3),
    at(2026, 0, 2),
    at(2026, 0, 1),
    at(2025, 11, 31),
  ]).toEqual(["Today", "Yesterday", "Jan 1", "Dec 31, 2025"]);
  // One that is still to come, too.
  const end = new Date(2027, 2, 21, 1, 4).toISOString();
  expect(dayAndTime(end, now)).toBe("Mar 21, 2027, 01:04");
});
