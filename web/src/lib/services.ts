import { useQuery } from "@tanstack/react-query"
import { api } from "@/lib/api"

export type ServiceAction = "start" | "stop" | "restart" | "check" | "update"
export interface ServiceStatus {
  id: string
  name: string
  connectionId?: string
  guestId?: number
  link?: string
  health: "healthy" | "unhealthy" | "unknown"
  checkedAt?: string
  latencyMs: number
  installed?: string
  latest?: string
  updates: "ok" | "update" | "different" | "error" | "unknown"
  versionsCheckedAt?: string
  actions: ServiceAction[]
  operation?: { action: ServiceAction; outcome: "running" | "succeeded" | "failed" | "unknown"; startedAt: string; finishedAt?: string }
}

export function useServices() {
  return useQuery({
    queryKey: ["services"],
    queryFn: () => api.get<ServiceStatus[]>("/services"),
    refetchInterval: 5_000,
  })
}

export const servicesCopy = {
  en: {
    title: "Services", description: "Application health, releases and lifecycle actions.",
    empty: "No services configured or visible to your account.", error: "Could not load services.",
    loading: "Loading services…", open: "Open service", guest: "Open guest", installed: "Installed", latest: "Latest",
    healthCheck: "Health checked", versionCheck: "Versions checked", confirm: "Confirm", cancel: "Cancel",
    warning: "This runs a configured server-side operation. The service may be interrupted.",
    healthy: "Healthy", unhealthy: "Unhealthy", unknown: "Unknown", ok: "Up to date", update: "Update available",
    different: "Different versions", errorState: "Check failed", running: "Running", succeeded: "Command completed",
    failed: "Command failed", accepted: "Operation accepted", busy: "An operation is already running.",
    start: "Start", stop: "Stop", restart: "Restart", check: "Check updates", install: "Install update",
    view: "View services", noTime: "Not checked", refresh: "Refresh"
  },
  ru: {
    title: "Сервисы", description: "Состояние приложений, версии и управление.",
    empty: "Нет настроенных или доступных вам сервисов.", error: "Не удалось загрузить сервисы.",
    loading: "Загрузка сервисов…", open: "Открыть сервис", guest: "Открыть VM/LXC", installed: "Установлено", latest: "Последняя версия",
    healthCheck: "Проверка доступности", versionCheck: "Проверка версий", confirm: "Подтвердить", cancel: "Отмена",
    warning: "Будет запущена настроенная серверная операция. Работа сервиса может прерваться.",
    healthy: "Работает", unhealthy: "Недоступен", unknown: "Неизвестно", ok: "Актуально", update: "Есть обновление",
    different: "Версии различаются", errorState: "Ошибка проверки", running: "Выполняется", succeeded: "Команда выполнена",
    failed: "Ошибка команды", accepted: "Операция принята", busy: "Другая операция уже выполняется.",
    start: "Запустить", stop: "Остановить", restart: "Перезапустить", check: "Проверить обновления", install: "Обновить",
    view: "Все сервисы", noTime: "Не проверялось", refresh: "Обновить данные"
  },
} as const

export type ServiceLanguage = keyof typeof servicesCopy
export function serviceLanguage(): ServiceLanguage {
  try {
    const saved = localStorage.getItem("ferrum:services-language")
    if (saved === "ru" || saved === "en") return saved
  } catch { /* storage unavailable */ }
  return typeof navigator !== "undefined" && navigator.language.toLowerCase().startsWith("ru") ? "ru" : "en"
}

export function saveServiceLanguage(language: ServiceLanguage) {
  try { localStorage.setItem("ferrum:services-language", language) } catch { /* storage unavailable */ }
}

export function guestPath(row: ServiceStatus) {
  if (!row.connectionId || !row.guestId) return undefined
  return "/inventory?" + new URLSearchParams({ conn: row.connectionId, focusGuest: String(row.guestId) })
}

export function safeServiceLink(raw?: string) {
  if (!raw) return undefined
  try {
    const url = new URL(raw)
    if (["https:", "http:"].includes(url.protocol) && !url.username && !url.password) return url.href
  } catch { /* malformed URL */ }
  return undefined
}
