// Shared play-time formatter for the player list and the statistics page.
// No imports, so contract tests can load this module in a vm without a bundler.

export type Translate = (key: string, named?: Record<string, unknown>) => string

// Formats a number of seconds with the stats.duration* messages, for example
// "45 秒", "59 分钟", "1 小时 1 分钟" or "2 天 3 小时". Partial units are cut off,
// never rounded up, so an in-progress session never shows more time than has
// actually passed. Missing or invalid values are shown as zero seconds.
export function formatDuration(seconds: number | null | undefined, t: Translate): string {
  const total = typeof seconds === 'number' && Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : 0
  if (total < 60) return t('stats.durationSeconds', { seconds: total })
  const minutes = Math.floor(total / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)
  if (days > 0) {
    const remainingHours = hours % 24
    return remainingHours > 0
      ? t('stats.durationDays', { days, hours: remainingHours })
      : t('stats.durationDaysOnly', { days })
  }
  if (hours > 0) {
    const remainingMinutes = minutes % 60
    return remainingMinutes > 0
      ? t('stats.durationHours', { hours, minutes: remainingMinutes })
      : t('stats.durationHoursOnly', { hours })
  }
  return t('stats.durationMinutes', { minutes })
}
