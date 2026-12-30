const regularHours = ["Ежедневно, 08:00–20:00"] as const;
const holidayHours = [
  "31 декабря 2026: 08:00–16:00",
  "1–3 января 2027: выходные",
  "С 4 января: ежедневно, 08:00–20:00",
] as const;

const moscowDate = new Intl.DateTimeFormat("en-CA", {
  timeZone: "Europe/Moscow",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
});

// These are physical shop hours only, not payment, delivery or order cutoffs.
export function storeHours(now = new Date()): readonly string[] {
  const parts = moscowDate.formatToParts(now);
  const day = ["year", "month", "day"]
    .map((type) => parts.find((part) => part.type === type)?.value)
    .join("-");
  return day >= "2026-12-30" && day <= "2027-01-03" ? holidayHours : regularHours;
}
