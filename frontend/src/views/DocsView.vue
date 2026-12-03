<script setup lang="ts">
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { renderMarkdown } from '@/composables/useMarkdown'
import {
  docsEntries,
  docsSource,
  docsSources,
  restrictedInternalDocs,
  type DocsCategory,
  type DocsEntry,
} from '@/data/docsCatalog'

const route = useRoute()
const router = useRouter()

const rawDocs = import.meta.glob('../../docs/*.md', {
  eager: true,
  query: '?raw',
  import: 'default',
}) as Record<string, string>

const markdownById = Object.fromEntries(
  Object.entries(rawDocs).map(([path, source]) => {
    const filename = path.split('/').pop() || ''
    return [filename.replace(/\.md$/, ''), source]
  }),
)

const categories: Array<'Все' | DocsCategory> = ['Все', 'Безопасность', 'Runtime', 'Операции']
const selectedCategory = computed(() => {
  const value = typeof route.query.category === 'string' ? route.query.category : 'Все'
  return categories.includes(value as typeof categories[number]) ? value : 'Все'
})
const searchQuery = computed(() => (typeof route.query.q === 'string' ? route.query.q : ''))

const selectedId = computed(() => (typeof route.params.docId === 'string' ? route.params.docId : ''))
const activeDoc = computed(() => docsEntries.find((doc) => doc.id === selectedId.value))
const activeSource = computed(() => docsSources.find((source) => source.id === activeDoc.value?.source) || docsSource)
const activeMarkdown = computed(() => {
  const source = activeDoc.value ? markdownById[activeDoc.value.id] || '' : ''
  // The presentation header already carries the document title. Removing the
  // first Markdown H1 keeps the reading view calm while retaining all source
  // content below it.
  return source.replace(/^\s*#\s+.+(?:\r?\n){1,2}/, '')
})
const renderedMarkdown = computed(() => renderMarkdown(activeMarkdown.value))

const filteredDocs = computed(() => {
  const query = searchQuery.value.trim().toLocaleLowerCase('ru')
  return docsEntries.filter((doc) => {
    const categoryMatches = selectedCategory.value === 'Все' || doc.category === selectedCategory.value
    const queryMatches = !query || [doc.title, doc.summary, doc.category].some((value) => value.toLocaleLowerCase('ru').includes(query))
    return categoryMatches && queryMatches
  })
})

const groupedDocs = computed(() => {
  const groups = new Map<string, DocsEntry[]>()
  for (const doc of filteredDocs.value) {
    const list = groups.get(doc.category) || []
    list.push(doc)
    groups.set(doc.category, list)
  }
  return [...groups.entries()]
})

function setCategory(category: typeof categories[number]) {
  router.replace({
    query: {
      ...route.query,
      category: category === 'Все' ? undefined : category,
    },
  })
}

function setSearch(value: string) {
  router.replace({
    query: {
      ...route.query,
      q: value || undefined,
    },
  })
}

function onSearchInput(event: Event) {
  setSearch((event.target as HTMLInputElement).value)
}

function openDoc(id: string) {
  router.push({ name: 'docs-document', params: { docId: id } })
}

function openOverview() {
  router.push({ name: 'docs', query: route.query })
}

function sourceUrl(doc: DocsEntry) {
  return `https://github.com/${docsSource.repository}/blob/${docsSource.ref}/${doc.path}`
}

watch(
  () => route.params.docId,
  () => window.scrollTo({ top: 0, behavior: 'smooth' }),
)
</script>

<template>
  <div class="docs-page">
    <header class="docs-nav">
      <RouterLink to="/docs" class="docs-brand" aria-label="Airlock documentation home">
        <span class="docs-brand-mark">A</span>
        <span>AIRLOCK</span>
      </RouterLink>
      <nav class="docs-nav-links" aria-label="Навигация документации">
        <RouterLink to="/docs" :class="{ active: !activeDoc }">Документация</RouterLink>
        <a :href="`https://github.com/${docsSource.repository}`" target="_blank" rel="noopener noreferrer">GitHub</a>
        <RouterLink to="/login" class="docs-login">Войти в Airlock</RouterLink>
      </nav>
    </header>

    <main>
      <section class="docs-hero">
        <div class="docs-hero-copy">
          <div class="docs-eyebrow"><span class="docs-eyebrow-dot" /> Публичная документация</div>
          <h1>Airlock изнутри</h1>
          <p>
            Архитектура, безопасность и эксплуатация платформы для AI-приложений.
            Начните с карты системы, а затем переходите к протоколам и границам доступа.
          </p>
          <div class="docs-hero-actions">
            <button class="docs-button docs-button-primary" type="button" @click="openDoc('mcp')">
              Начать с исполнения MCP <span class="pi pi-arrow-up-right" />
            </button>
            <a class="docs-button docs-button-quiet" :href="`https://github.com/${docsSource.repository}/tree/${docsSource.ref}/docs`" target="_blank" rel="noopener noreferrer">
              Открыть исходники <span class="pi pi-external-link" />
            </a>
          </div>
        </div>
        <div class="docs-hero-diagram" aria-hidden="true">
          <div class="docs-orbit docs-orbit-outer" />
          <div class="docs-orbit docs-orbit-inner" />
          <div class="docs-diagram-core">A</div>
          <span class="docs-orbit-label docs-orbit-label-top">identity</span>
          <span class="docs-orbit-label docs-orbit-label-right">runtime</span>
          <span class="docs-orbit-label docs-orbit-label-bottom">audit</span>
          <span class="docs-orbit-label docs-orbit-label-left">MCP</span>
        </div>
      </section>

      <section class="docs-stat-row" aria-label="Состав документации">
        <div><strong>{{ docsEntries.length }}</strong><span>документов</span></div>
        <div><strong>3</strong><span>направления</span></div>
        <div><strong>1</strong><span>публичный источник</span></div>
        <div class="docs-stat-source"><span class="docs-source-dot" /> Снимок из <code>{{ docsSource.repository }}</code></div>
      </section>

      <section class="docs-workspace">
        <aside class="docs-sidebar">
          <div class="docs-sidebar-heading">
            <span>Содержание</span>
            <span class="docs-sidebar-count">{{ filteredDocs.length }}</span>
          </div>
          <label class="docs-search">
            <span class="pi pi-search" />
            <input :value="searchQuery" type="search" placeholder="Найти документ" @input="onSearchInput" />
            <kbd>⌘ K</kbd>
          </label>
          <div class="docs-filters" aria-label="Фильтр по разделам">
            <button v-for="category in categories" :key="category" type="button" :class="{ active: selectedCategory === category }" @click="setCategory(category)">
              {{ category }}
            </button>
          </div>
          <nav class="docs-toc" aria-label="Документы">
            <div v-for="([category, docs]) in groupedDocs" :key="category" class="docs-toc-group">
              <div class="docs-toc-label">{{ category }}</div>
              <button v-for="doc in docs" :key="doc.id" type="button" :class="['docs-toc-item', { active: activeDoc?.id === doc.id }]" @click="openDoc(doc.id)">
                <span class="docs-toc-icon pi pi-file" />
                <span>{{ doc.title }}</span>
                <span v-if="activeDoc?.id === doc.id" class="pi pi-arrow-right" />
              </button>
            </div>
            <p v-if="filteredDocs.length === 0" class="docs-empty">Ничего не найдено</p>
          </nav>
        </aside>

        <section class="docs-reading">
          <template v-if="activeDoc">
            <div class="docs-breadcrumb"><button type="button" @click="openOverview">Документация</button><span>/</span><span>{{ activeDoc.category }}</span><span>/</span><strong>{{ activeDoc.title }}</strong></div>
            <header class="docs-article-header">
              <div class="docs-article-kicker">{{ activeDoc.category }} <span>·</span> {{ activeSource.label }}</div>
              <h2>{{ activeDoc.title }}</h2>
              <p>{{ activeDoc.summary }}</p>
              <div class="docs-article-meta">
                <span><span class="pi pi-git-branch" /> {{ activeSource.repository }} / {{ activeSource.ref }}</span>
                <a :href="sourceUrl(activeDoc)" target="_blank" rel="noopener noreferrer">Исходник <span class="pi pi-external-link" /></a>
              </div>
            </header>
            <article class="docs-markdown" v-html="renderedMarkdown" />
            <footer class="docs-article-footer">
              <span>Следующий документ</span>
              <button v-for="relatedId in activeDoc.related.slice(0, 1)" :key="relatedId" type="button" @click="openDoc(relatedId)">
                {{ docsEntries.find((doc) => doc.id === relatedId)?.title }} <span class="pi pi-arrow-right" />
              </button>
            </footer>
          </template>

          <template v-else>
            <div class="docs-overview">
              <div class="docs-breadcrumb"><strong>Документация</strong><span>/</span><span>Обзор</span></div>
              <div class="docs-overview-intro">
                <div class="docs-article-kicker">Карта системы</div>
                <h2>Соберите целостную картину Airlock</h2>
                <p>Документы собраны вокруг трёх вопросов: кто получает доступ, как выполняются действия и как система сохраняет контроль над результатом.</p>
              </div>
              <div class="docs-pillars">
                <button type="button" class="docs-pillar docs-pillar-security" @click="setCategory('Безопасность')">
                  <span class="docs-pillar-icon pi pi-shield" /><span class="docs-pillar-number">01</span><strong>Безопасность</strong><p>Identity, grants, secrets и границы хоста.</p><span class="pi pi-arrow-up-right" />
                </button>
                <button type="button" class="docs-pillar docs-pillar-runtime" @click="setCategory('Runtime')">
                  <span class="docs-pillar-icon pi pi-bolt" /><span class="docs-pillar-number">02</span><strong>Runtime</strong><p>Агенты, MCP, executor и уведомления.</p><span class="pi pi-arrow-up-right" />
                </button>
                <button type="button" class="docs-pillar docs-pillar-operations" @click="setCategory('Операции')">
                  <span class="docs-pillar-icon pi pi-sliders-h" /><span class="docs-pillar-number">03</span><strong>Операции</strong><p>Хосты, артефакты и контроль эксплуатации.</p><span class="pi pi-arrow-up-right" />
                </button>
              </div>
              <div class="docs-source-panel">
                <div class="docs-source-panel-icon"><span class="pi pi-sync" /></div>
                <div><strong>Источник документации</strong><p>Сейчас каталог собирается из <code>docs/</code> репозитория ядра при сборке фронтенда. Следующим шагом подключим обновление из Airlock Internal по явному списку публичных файлов.</p></div>
                <a :href="docsSources[1].url" target="_blank" rel="noopener noreferrer">Airlock Internal <span class="pi pi-external-link" /></a>
              </div>
              <div class="docs-internal-note">
                <span class="pi pi-lock" /><div><strong>Internal остаётся отдельным слоем</strong><p>Операционные документы видны только как источник и метаданные. Серверные пути, образы и инструкции восстановления не попадают в публичный каталог.</p></div>
              </div>
              <div class="docs-overview-cta"><span>Готовы разобраться глубже?</span><button type="button" @click="openDoc('auth-execution-security')">Открыть раздел безопасности <span class="pi pi-arrow-right" /></button></div>
            </div>
          </template>
        </section>
      </section>
    </main>

    <footer class="docs-footer"><span>Airlock documentation</span><span>Source: <a :href="docsSource.url" target="_blank" rel="noopener noreferrer">{{ docsSource.repository }}</a> · {{ docsSource.ref }} · {{ docsSource.commit }}</span></footer>
  </div>
</template>

<style scoped>
.docs-page { min-height: 100vh; color: var(--p-text-color); background: var(--p-surface-0); }
.docs-nav { height: 4.5rem; display: flex; align-items: center; justify-content: space-between; max-width: 1240px; margin: 0 auto; padding: 0 2rem; border-bottom: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); }
.docs-brand { display: inline-flex; align-items: center; gap: .65rem; color: inherit; text-decoration: none; font-size: .82rem; font-weight: 800; letter-spacing: .16em; }
.docs-brand-mark { display: inline-grid; place-items: center; width: 1.65rem; height: 1.65rem; border-radius: .45rem; color: #fff; background: #101828; font-size: .9rem; letter-spacing: 0; }
html.dark .docs-brand-mark { background: #f3f5f7; color: #101828; }
.docs-nav-links { display: flex; align-items: center; gap: 1.7rem; font-size: .88rem; }
.docs-nav-links a { color: var(--p-text-muted-color); text-decoration: none; transition: color .2s ease; }
.docs-nav-links a:hover, .docs-nav-links a.active { color: var(--p-text-color); }
.docs-login { color: var(--p-text-color) !important; padding: .55rem .85rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 18%, transparent); border-radius: .55rem; }
.docs-hero { max-width: 1240px; min-height: 28rem; display: flex; align-items: center; justify-content: space-between; gap: 3rem; margin: 0 auto; padding: 5.2rem 2rem 4.3rem; }
.docs-hero-copy { max-width: 700px; }
.docs-eyebrow, .docs-article-kicker { color: var(--p-primary-color); text-transform: uppercase; letter-spacing: .13em; font-weight: 800; font-size: .68rem; }
.docs-eyebrow { display: flex; align-items: center; gap: .55rem; margin-bottom: 1.1rem; }
.docs-eyebrow-dot, .docs-source-dot { width: .45rem; height: .45rem; border-radius: 50%; background: #16a77a; box-shadow: 0 0 0 .25rem color-mix(in srgb, #16a77a 15%, transparent); }
.docs-hero h1 { max-width: 680px; margin: 0; font-size: clamp(2.8rem, 6vw, 5.6rem); line-height: .98; letter-spacing: -.065em; font-weight: 750; }
.docs-hero-copy > p { max-width: 590px; margin: 1.7rem 0 0; color: var(--p-text-muted-color); font-size: 1.12rem; line-height: 1.65; }
.docs-hero-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .7rem; margin-top: 2rem; }
.docs-button { display: inline-flex; align-items: center; gap: .65rem; border-radius: .55rem; padding: .78rem 1rem; font: inherit; font-size: .88rem; font-weight: 650; text-decoration: none; cursor: pointer; }
.docs-button-primary { border: 1px solid #1f2937; color: #fff; background: #111827; }
.docs-button-primary:hover { background: #263244; }
.docs-button-quiet { color: var(--p-text-color); border: 1px solid color-mix(in srgb, var(--p-text-color) 14%, transparent); }
.docs-button-quiet:hover { background: color-mix(in srgb, var(--p-text-color) 5%, transparent); }
html.dark .docs-button-primary { color: #111827; background: #f4f6f8; border-color: #f4f6f8; }
.docs-hero-diagram { position: relative; flex: none; width: 18rem; height: 18rem; margin-right: 5rem; }
.docs-orbit { position: absolute; inset: 0; border: 1px solid color-mix(in srgb, var(--p-primary-color) 26%, transparent); border-radius: 50%; transform: rotate(-24deg) scaleY(.45); }
.docs-orbit-inner { inset: 2.8rem; transform: rotate(58deg) scaleY(.55); border-color: color-mix(in srgb, var(--p-text-color) 18%, transparent); }
.docs-diagram-core { position: absolute; left: 50%; top: 50%; display: grid; place-items: center; width: 4.3rem; height: 4.3rem; transform: translate(-50%, -50%); border-radius: 1.2rem; color: #fff; background: var(--p-primary-color); box-shadow: 0 0 0 1rem color-mix(in srgb, var(--p-primary-color) 10%, transparent), 0 1.5rem 3rem color-mix(in srgb, var(--p-primary-color) 25%, transparent); font-size: 1.8rem; font-weight: 800; }
.docs-orbit-label { position: absolute; padding: .25rem .45rem; border-radius: .35rem; background: var(--p-surface-0); color: var(--p-text-muted-color); font-size: .65rem; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.docs-orbit-label-top { left: 43%; top: -1rem; }.docs-orbit-label-right { right: -3.2rem; top: 49%; }.docs-orbit-label-bottom { left: 41%; bottom: -1rem; }.docs-orbit-label-left { left: -2.3rem; top: 49%; }
.docs-stat-row { max-width: 1240px; margin: 0 auto; padding: 1.1rem 2rem; display: flex; align-items: center; gap: 2.7rem; border-top: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); border-bottom: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); }
.docs-stat-row > div { display: flex; align-items: baseline; gap: .45rem; color: var(--p-text-muted-color); font-size: .75rem; }.docs-stat-row strong { color: var(--p-text-color); font-size: 1.05rem; }.docs-stat-source { margin-left: auto; gap: .65rem !important; }.docs-stat-source code { color: var(--p-text-color); font-size: .75rem; }
.docs-workspace { max-width: 1240px; display: grid; grid-template-columns: 280px minmax(0, 1fr); gap: 3rem; margin: 0 auto; padding: 3rem 2rem 5rem; }
.docs-sidebar { align-self: start; position: sticky; top: 1.5rem; }.docs-sidebar-heading { display: flex; justify-content: space-between; align-items: center; margin-bottom: 1rem; font-size: .73rem; font-weight: 800; letter-spacing: .12em; text-transform: uppercase; }.docs-sidebar-count { color: var(--p-text-muted-color); font-weight: 500; letter-spacing: 0; }
.docs-search { display: flex; align-items: center; gap: .55rem; padding: .65rem .7rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 13%, transparent); border-radius: .5rem; color: var(--p-text-muted-color); }.docs-search input { min-width: 0; flex: 1; border: 0; outline: 0; color: var(--p-text-color); background: transparent; font: inherit; font-size: .78rem; }.docs-search kbd { padding: .12rem .25rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 12%, transparent); border-radius: .25rem; font-size: .6rem; }
.docs-filters { display: flex; gap: .3rem; flex-wrap: wrap; margin: 1rem 0 1.35rem; }.docs-filters button { padding: .35rem .5rem; border: 0; border-radius: .35rem; color: var(--p-text-muted-color); background: transparent; font: inherit; font-size: .72rem; cursor: pointer; }.docs-filters button:hover, .docs-filters button.active { color: var(--p-text-color); background: color-mix(in srgb, var(--p-primary-color) 10%, transparent); }
.docs-toc-group + .docs-toc-group { margin-top: 1.3rem; }.docs-toc-label { margin-bottom: .35rem; color: var(--p-text-muted-color); font-size: .64rem; font-weight: 800; letter-spacing: .1em; text-transform: uppercase; }.docs-toc-item { width: 100%; display: flex; align-items: center; gap: .55rem; padding: .58rem .55rem; border: 0; border-radius: .45rem; color: var(--p-text-muted-color); background: transparent; text-align: left; font: inherit; font-size: .78rem; line-height: 1.3; cursor: pointer; }.docs-toc-item span:nth-child(2) { flex: 1; }.docs-toc-item:hover, .docs-toc-item.active { color: var(--p-text-color); background: color-mix(in srgb, var(--p-primary-color) 9%, transparent); }.docs-toc-item.active { font-weight: 650; }.docs-toc-icon { color: var(--p-text-muted-color); font-size: .7rem; }.docs-empty { color: var(--p-text-muted-color); font-size: .82rem; }
.docs-reading { min-width: 0; }.docs-breadcrumb { display: flex; align-items: center; flex-wrap: wrap; gap: .45rem; color: var(--p-text-muted-color); font-size: .72rem; }.docs-breadcrumb button { border: 0; padding: 0; color: inherit; background: transparent; font: inherit; cursor: pointer; }.docs-breadcrumb strong { color: var(--p-text-color); font-weight: 600; }
.docs-article-header { max-width: 760px; padding: 2.25rem 0 2.2rem; border-bottom: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); }.docs-article-header h2, .docs-overview-intro h2 { margin: .75rem 0 .9rem; font-size: clamp(2rem, 4vw, 3.3rem); line-height: 1.06; letter-spacing: -.045em; }.docs-article-header p, .docs-overview-intro p { margin: 0; color: var(--p-text-muted-color); font-size: 1rem; line-height: 1.65; }.docs-article-meta { display: flex; align-items: center; flex-wrap: wrap; gap: .8rem 1.4rem; margin-top: 1.45rem; color: var(--p-text-muted-color); font-size: .72rem; }.docs-article-meta a { color: var(--p-primary-color); text-decoration: none; }.docs-article-meta .pi { margin-right: .25rem; }
.docs-markdown { max-width: 760px; padding: 2.2rem 0; color: var(--p-text-color); font-size: .96rem; line-height: 1.75; }.docs-markdown :deep(h2) { margin: 2.1rem 0 .75rem; font-size: 1.55rem; letter-spacing: -.025em; }.docs-markdown :deep(h3) { margin: 1.65rem 0 .55rem; font-size: 1.12rem; }.docs-markdown :deep(p), .docs-markdown :deep(ul), .docs-markdown :deep(ol), .docs-markdown :deep(blockquote), .docs-markdown :deep(pre), .docs-markdown :deep(table) { margin: 0 0 1rem; }.docs-markdown :deep(ul), .docs-markdown :deep(ol) { padding-left: 1.35rem; }.docs-markdown :deep(a) { color: var(--p-primary-color); }.docs-markdown :deep(code) { padding: .14rem .3rem; border-radius: .28rem; background: color-mix(in srgb, var(--p-text-color) 8%, transparent); font-size: .84em; }.docs-markdown :deep(pre) { overflow: auto; padding: 1rem 1.15rem; border-radius: .6rem; background: #111827; color: #e5e7eb; }.docs-markdown :deep(pre code) { padding: 0; background: transparent; }.docs-markdown :deep(blockquote) { padding: .1rem 0 .1rem 1rem; border-left: 2px solid var(--p-primary-color); color: var(--p-text-muted-color); }.docs-markdown :deep(table) { display: block; overflow-x: auto; border-collapse: collapse; }.docs-markdown :deep(th), .docs-markdown :deep(td) { padding: .55rem .7rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 12%, transparent); text-align: left; }
.docs-article-footer { display: flex; align-items: center; justify-content: space-between; gap: 1rem; padding-top: 1.5rem; border-top: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); color: var(--p-text-muted-color); font-size: .73rem; }.docs-article-footer button, .docs-overview-cta button { display: inline-flex; align-items: center; gap: .55rem; border: 0; color: var(--p-primary-color); background: transparent; font: inherit; font-weight: 650; cursor: pointer; }
.docs-overview-intro { max-width: 720px; padding: 2.25rem 0 1.8rem; }.docs-pillars { display: grid; grid-template-columns: repeat(3, 1fr); gap: .8rem; }.docs-pillar { position: relative; min-height: 12.5rem; display: flex; flex-direction: column; align-items: flex-start; padding: 1.25rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 12%, transparent); border-radius: .7rem; color: var(--p-text-color); background: color-mix(in srgb, var(--p-surface-0) 88%, var(--p-primary-color)); text-align: left; cursor: pointer; transition: transform .2s ease, border-color .2s ease; }.docs-pillar:hover { transform: translateY(-3px); border-color: color-mix(in srgb, var(--p-primary-color) 48%, transparent); }.docs-pillar-icon { margin-bottom: 1.8rem; color: var(--p-primary-color); font-size: 1.05rem; }.docs-pillar-number { position: absolute; top: 1.25rem; right: 1.25rem; color: var(--p-text-muted-color); font: .67rem ui-monospace, SFMono-Regular, Menlo, monospace; }.docs-pillar strong { font-size: 1rem; }.docs-pillar p { margin: .4rem 0 1rem; color: var(--p-text-muted-color); font-size: .78rem; line-height: 1.45; }.docs-pillar > .pi:last-child { margin-top: auto; color: var(--p-primary-color); }.docs-pillar-security { background: color-mix(in srgb, #b5c7e9 14%, var(--p-surface-0)); }.docs-pillar-runtime { background: color-mix(in srgb, #b7e5d2 14%, var(--p-surface-0)); }.docs-pillar-operations { background: color-mix(in srgb, #efcf9d 14%, var(--p-surface-0)); }
.docs-source-panel, .docs-internal-note { display: flex; align-items: center; gap: .9rem; margin-top: 1.4rem; padding: 1rem 1.1rem; border: 1px solid color-mix(in srgb, var(--p-text-color) 11%, transparent); border-radius: .65rem; }.docs-source-panel-icon { display: grid; place-items: center; flex: none; width: 2rem; height: 2rem; border-radius: .45rem; color: var(--p-primary-color); background: color-mix(in srgb, var(--p-primary-color) 11%, transparent); }.docs-source-panel > div:nth-child(2), .docs-internal-note > div { flex: 1; }.docs-source-panel strong, .docs-internal-note strong { font-size: .82rem; }.docs-source-panel p, .docs-internal-note p { margin: .25rem 0 0; color: var(--p-text-muted-color); font-size: .73rem; line-height: 1.5; }.docs-source-panel code { color: var(--p-text-color); }.docs-source-panel a { display: inline-flex; align-items: center; gap: .35rem; flex: none; color: var(--p-primary-color); font-size: .72rem; text-decoration: none; }.docs-internal-note { align-items: flex-start; color: var(--p-text-muted-color); background: color-mix(in srgb, var(--p-text-color) 3%, transparent); }.docs-internal-note > .pi { margin-top: .2rem; color: var(--p-text-muted-color); }.docs-overview-cta { display: flex; align-items: center; justify-content: space-between; gap: 1rem; margin-top: 2.2rem; padding-top: 1.5rem; border-top: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); color: var(--p-text-muted-color); font-size: .82rem; }
.docs-footer { max-width: 1240px; display: flex; justify-content: space-between; gap: 1rem; margin: 0 auto; padding: 1.4rem 2rem 2rem; border-top: 1px solid color-mix(in srgb, var(--p-text-color) 10%, transparent); color: var(--p-text-muted-color); font-size: .7rem; }.docs-footer a { color: inherit; }
@media (max-width: 900px) { .docs-hero { padding-top: 4rem; }.docs-hero-diagram { width: 13rem; height: 13rem; margin-right: 1rem; }.docs-workspace { grid-template-columns: 220px minmax(0, 1fr); gap: 2rem; } }
@media (max-width: 700px) { .docs-nav { padding: 0 1.1rem; }.docs-nav-links { gap: .7rem; }.docs-nav-links a:not(.docs-login) { display: none; }.docs-login { font-size: .72rem; }.docs-hero { min-height: auto; display: block; padding: 3.5rem 1.1rem 3rem; }.docs-hero h1 { font-size: 3.35rem; }.docs-hero-copy > p { font-size: .98rem; }.docs-hero-diagram { width: 12rem; height: 12rem; margin: 3rem auto .5rem; }.docs-stat-row { overflow-x: auto; gap: 1.5rem; padding: 1rem 1.1rem; }.docs-stat-row > div { white-space: nowrap; }.docs-stat-source { margin-left: 0; }.docs-workspace { display: block; padding: 2rem 1.1rem 4rem; }.docs-sidebar { position: static; margin-bottom: 2.5rem; }.docs-toc { max-height: 18rem; overflow-y: auto; }.docs-pillars { grid-template-columns: 1fr; }.docs-source-panel, .docs-internal-note { align-items: flex-start; flex-wrap: wrap; }.docs-source-panel a { margin-left: 2.9rem; }.docs-overview-cta, .docs-footer { display: block; }.docs-overview-cta button { margin-top: .8rem; }.docs-footer { padding-left: 1.1rem; padding-right: 1.1rem; }.docs-footer span { display: block; }.docs-footer span + span { margin-top: .5rem; } }
</style>
