import type { BilingualText, Lang } from "./api";

const numberFormat = (lang: Lang, digits = 2) =>
  new Intl.NumberFormat(lang === "zh" ? "zh-CN" : "en-US", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });

export function formatCredits(value: number, lang: Lang): string {
  const digits = Math.abs(value) > 0 && Math.abs(value) < 0.1 ? 3 : 2;
  return numberFormat(lang, digits).format(value || 0);
}

export function formatPercent(value: number, lang: Lang): string {
  return new Intl.NumberFormat(lang === "zh" ? "zh-CN" : "en-US", {
    style: "percent",
    maximumFractionDigits: 0,
  }).format(value);
}

export function formatMinutes(value: number, lang: Lang): string {
  return `${new Intl.NumberFormat(lang === "zh" ? "zh-CN" : "en-US", {
    maximumFractionDigits: value < 10 ? 1 : 0,
  }).format(value)}${lang === "zh" ? " 分钟" : " min"}`;
}

export function formatDateTime(iso: string | undefined, lang: Lang): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(lang === "zh" ? "zh-CN" : "en-US", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

export function formatClock(iso: string | undefined, lang: Lang): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(lang === "zh" ? "zh-CN" : "en-US", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(date);
}

export function timeAgo(iso: string | undefined, lang: Lang): string {
  if (!iso) return "—";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "—";
  const seconds = Math.max(0, Math.round((Date.now() - then) / 1000));
  const formatter = new Intl.RelativeTimeFormat(lang === "zh" ? "zh-CN" : "en-US", { numeric: "auto" });
  if (seconds < 60) return formatter.format(-seconds, "second");
  if (seconds < 3600) return formatter.format(-Math.round(seconds / 60), "minute");
  if (seconds < 86400) return formatter.format(-Math.round(seconds / 3600), "hour");
  return formatter.format(-Math.round(seconds / 86400), "day");
}

export function pickText(text: BilingualText | undefined, lang: Lang): string {
  if (!text) return "";
  return lang === "en" ? text.en || text.zh : text.zh || text.en;
}

export function qosKey(qos: string): string {
  const key = qos.toLowerCase();
  const known = ["interactive", "standard", "batch", "opportunistic", "reserved", "urgent"];
  return known.includes(key) ? `qos.${key}` : `qos.${key}`;
}

export function stateTone(state: string): "live" | "warm" | "quiet" | "bad" {
  if (["RUNNING", "CLAIMING", "OFFERED", "STARTING", "SMOKE_TEST"].includes(state)) return "live";
  if (["QUEUED", "WAITING_BUDGET", "CHECKPOINTING"].includes(state)) return "warm";
  if (["FAILED", "EXPIRED"].includes(state)) return "bad";
  return "quiet";
}

export function classNames(...values: (string | false | undefined | null)[]): string {
  return values.filter(Boolean).join(" ");
}
