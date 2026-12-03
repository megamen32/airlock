export type DocsCategory = 'Безопасность' | 'Runtime' | 'Операции'

export interface DocsSource {
  id: string
  label: string
  repository: string
  ref: string
  commit: string
  url: string
  path: string
  public: boolean
}

export interface DocsEntry {
  id: string
  title: string
  category: DocsCategory
  summary: string
  path: string
  source: string
  related: string[]
}

export const docsSources: DocsSource[] = [
  {
    id: 'airlock-core',
    label: 'Airlock core',
    repository: 'megamen32/airlock',
    ref: 'main',
    commit: 'a100fd5',
    url: 'https://github.com/megamen32/airlock',
    path: 'docs',
    public: true,
  },
  {
    id: 'airlock-admin',
    label: 'Airlock Internal',
    repository: 'airlockrun/airlockrun-internal',
    ref: 'main',
    commit: '',
    url: 'https://github.com/airlockrun/airlockrun-internal',
    path: 'docs',
    public: false,
  },
]

export const docsEntries: DocsEntry[] = [
  {
    id: 'agent-isolation',
    title: 'Изоляция агентов и защита хоста',
    category: 'Безопасность',
    summary: 'Как Airlock ограничивает контейнеры агентов и какие границы остаются у оператора.',
    path: 'docs/agent-isolation.md',
    source: 'airlock-core',
    related: ['auth-execution-security', 'secret-storage'],
  },
  {
    id: 'application-agents',
    title: 'Агенты задач приложения',
    category: 'Runtime',
    summary: 'Модель app-owned агентских циклов, сессий, запусков, лимитов и durable execution.',
    path: 'docs/application-agents.md',
    source: 'airlock-core',
    related: ['mcp', 'notifications'],
  },
  {
    id: 'auth-execution-security',
    title: 'Аутентификация и безопасность исполнения',
    category: 'Безопасность',
    summary: 'Границы полномочий браузера, приложения, MCP, хостов, webhook и SDK listener.',
    path: 'docs/auth-execution-security.md',
    source: 'airlock-core',
    related: ['agent-isolation', 'hosts'],
  },
  {
    id: 'connector-artifact-api',
    title: 'API артефактов коннекторов',
    category: 'Операции',
    summary: 'Операторский API для просмотра и скачивания артефактов коннекторов.',
    path: 'docs/connector-artifact-api.md',
    source: 'airlock-core',
    related: ['hosts', 'secret-storage'],
  },
  {
    id: 'hosts',
    title: 'Хосты',
    category: 'Операции',
    summary: 'Регистрация airlock-host, режимы локального доступа и управление заданиями.',
    path: 'docs/hosts.md',
    source: 'airlock-core',
    related: ['connector-artifact-api', 'auth-execution-security'],
  },
  {
    id: 'js-executor-release',
    title: 'Распространение JavaScript Executor',
    category: 'Runtime',
    summary: 'Источники, идентичности и release gate для JavaScript Executor.',
    path: 'docs/js-executor-release.md',
    source: 'airlock-core',
    related: ['mcp', 'application-agents'],
  },
  {
    id: 'mcp',
    title: 'Исполнение MCP',
    category: 'Runtime',
    summary: 'Stateless MCP, протокол, авторизация, отмена и требования к деплою.',
    path: 'docs/mcp.md',
    source: 'airlock-core',
    related: ['application-agents', 'auth-execution-security'],
  },
  {
    id: 'notifications',
    title: 'Тематические уведомления',
    category: 'Runtime',
    summary: 'Подписки, маршрутизация bridge/web и доставка уведомлений.',
    path: 'docs/notifications.md',
    source: 'airlock-core',
    related: ['application-agents', 'mcp'],
  },
  {
    id: 'secret-storage',
    title: 'Хранение секретов и ротация ключей',
    category: 'Безопасность',
    summary: 'Формат зашифрованных секретов и безопасная координация ротации ключей.',
    path: 'docs/secret-storage.md',
    source: 'airlock-core',
    related: ['auth-execution-security', 'connector-artifact-api'],
  },
]

export const restrictedInternalDocs = [
  {
    title: 'Airlock Internal: подготовка обновления исходников',
    path: 'docs/UPGRADE-INTERNAL-2026-10-16.md',
    url: 'https://github.com/airlockrun/airlockrun-internal/blob/main/docs/UPGRADE-INTERNAL-2026-10-16.md',
  },
]

export const docsSource = docsSources[0]
