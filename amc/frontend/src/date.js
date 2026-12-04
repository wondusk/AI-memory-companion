// 本地日期字符串（YYYY-MM-DD）。不要用 toISOString()：它按 UTC 取日期，
// 在东八区凌晨 0–8 点会算成前一天。
export function localDate(d = new Date()) {
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}