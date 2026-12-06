import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { ActivityCalendar } from "./ActivityCalendar";
import { initLocale } from "../i18n/i18n";

afterEach(cleanup);

test("short daily activity exposes each date and its values as a list", () => {
  initLocale("en");
  render(
    <ActivityCalendar
      days={[
        {
          date: "2024-03-01",
          totalTokens: 1234,
          inputTokens: 1234,
          outputTokens: 0,
          cachedTokens: 0,
          requests: 2,
          manual: true,
        },
      ]}
      timezone="UTC"
      end="2024-03-01"
      period="7"
      mode="days"
    />,
  );
  const list = screen.getByRole("list", { name: "Token activity" });
  expect(within(list).getAllByRole("listitem")).toHaveLength(7);
  const day = within(list).getByRole("listitem", {
    name: "2024-03-01 · 1,234 tokens · Requests: 2",
  });
  expect(day).toHaveAttribute(
    "title",
    "2024-03-01 · 1,234 tokens · Requests: 2",
  );
  expect(
    within(list).getByRole("listitem", {
      name: "2024-02-29 · No recorded data · Requests: 0",
    }),
  ).toBeInTheDocument();
});

test("short periods show exactly the selected rolling dates in every mode", () => {
  initLocale("en");
  const days = [
    {
      date: "2024-02-01",
      totalTokens: 100,
      inputTokens: 100,
      outputTokens: 0,
      cachedTokens: 0,
      requests: 1,
      manual: true,
    },
    {
      date: "2024-02-29",
      totalTokens: 10,
      inputTokens: 10,
      outputTokens: 0,
      cachedTokens: 0,
      requests: 1,
      manual: true,
    },
    {
      date: "2024-03-01",
      totalTokens: 20,
      inputTokens: 20,
      outputTokens: 0,
      cachedTokens: 0,
      requests: 1,
      manual: true,
    },
  ];
  const props = { days, timezone: "UTC", end: "2024-03-01" } as const;
  const { rerender } = render(
    <ActivityCalendar {...props} mode="days" period="7" />,
  );
  expect(
    screen.getByTestId("statistics-calendar").querySelectorAll("[title]"),
  ).toHaveLength(7);
  expect(screen.getByTitle(/2024-02-24/)).toBeInTheDocument();
  expect(screen.getByTitle(/2024-03-01/)).toBeInTheDocument();
  rerender(<ActivityCalendar {...props} mode="days" period="30" />);
  expect(
    screen.getByTestId("statistics-calendar").querySelectorAll("[title]"),
  ).toHaveLength(30);
  expect(screen.getByTitle(/2024-02-01/)).toBeInTheDocument();
  rerender(<ActivityCalendar {...props} mode="weeks" period="30" />);
  expect(
    screen
      .getByTestId("statistics-calendar")
      .querySelectorAll(".statistics-bar-slot"),
  ).toHaveLength(5);
  rerender(<ActivityCalendar {...props} mode="cumulative" period="7" />);
  expect(
    screen
      .getByTestId("statistics-calendar")
      .querySelectorAll(".statistics-bar-slot"),
  ).toHaveLength(7);
  expect(screen.getByTitle("2024-03-01 · 30")).toBeInTheDocument();
  rerender(<ActivityCalendar {...props} mode="days" period="year" />);
  expect(
    screen.getByTestId("statistics-calendar").querySelectorAll("[title]")
      .length,
  ).toBeGreaterThan(365);
});
