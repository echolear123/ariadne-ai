import test from 'node:test'
import assert from 'node:assert/strict'
import {
  READER_ACTIONS,
  initialReaderState,
  readerReducer,
  parseCalibreUri,
  buildCalibreUri,
  buildReaderPath,
  makeAnchorFromOffset,
  extractAnchorOffset,
  resolveAnchorChapter,
  resolveTocChapterId,
  resolveContentLink,
  computeOverallPercent,
} from '../src/pages/library/readerReducer.js'
import {
  dslQuote,
  composeLibraryQuery,
  splitListInput,
  joinListInput,
  collectFilterOptions,
  importStatusMessage,
  formFromBookDetail,
  buildPatchFromForm,
  candidateToFormPatch,
} from '../src/pages/library/libraryUtils.js'

test('parseCalibreUri 解析合法与非法引用', () => {
  assert.deepEqual(parseCalibreUri('calibre://12#epubcfi(/6/4[c1]!/4)'), {
    bookId: 12,
    anchor: 'epubcfi(/6/4[c1]!/4)',
  })
  assert.deepEqual(parseCalibreUri(' calibre://7#ariadne:c1:120 '), {
    bookId: 7,
    anchor: 'ariadne:c1:120',
  })
  assert.deepEqual(parseCalibreUri('calibre://7'), { bookId: 7, anchor: '' })
  assert.deepEqual(parseCalibreUri('CALIBRE://3#x'), { bookId: 3, anchor: 'x' })
  for (const bad of ['', 'http://example.com', 'calibre://', 'calibre://abc#x', 'calibre://0#a', 'calibre://-1#a', 'book://1']) {
    assert.equal(parseCalibreUri(bad), null, bad)
  }
  assert.equal(parseCalibreUri(null), null)
})

test('buildCalibreUri / buildReaderPath / 锚点工具函数', () => {
  assert.equal(buildCalibreUri(12, 'epubcfi(/6/4[c1]!/4)'), 'calibre://12#epubcfi(/6/4[c1]!/4)')
  assert.equal(buildCalibreUri(12), 'calibre://12')
  assert.equal(buildCalibreUri(0, 'x'), '')
  assert.equal(buildReaderPath(12), '/library/read/12')
  assert.equal(buildReaderPath(12, 'ariadne:c1:10'), '/library/read/12?anchor=ariadne%3Ac1%3A10')

  const anchor = makeAnchorFromOffset('EPUB', 'c1', 'epubcfi(/6/4[c1]!/4)', 120)
  assert.equal(anchor, 'epubcfi(/6/4[c1]!/4/2/1:120)')
  assert.equal(extractAnchorOffset(anchor), 120)
  assert.equal(makeAnchorFromOffset('TXT', 'c0', '', 42), 'ariadne:c0:42')
  assert.equal(extractAnchorOffset('ariadne:c0:42'), 42)
  assert.equal(extractAnchorOffset(''), 0)

  const chapters = [
    { id: 'c1', cfi_base: 'epubcfi(/6/4[c1]!/4)' },
    { id: 'c2', cfi_base: 'epubcfi(/6/6[c2]!/4)' },
  ]
  assert.equal(resolveAnchorChapter('ariadne:c2:15', chapters), 'c2')
  assert.equal(resolveAnchorChapter('epubcfi(/6/6[c2]!/4/2/1:30)', chapters), 'c2')
  assert.equal(resolveAnchorChapter('epubcfi(/6/4[c1]!/4/2/1:0)', chapters), 'c1')
  assert.equal(resolveAnchorChapter('epubcfi(/6/8[c9]!/4)', chapters), '')
  assert.equal(resolveAnchorChapter('', chapters), '')
  assert.equal(resolveTocChapterId('text/c2.xhtml#top', [
    { id: 'c1', href: 'text/c1.xhtml' }, { id: 'c2', href: 'text/c2.xhtml' },
  ]), 'c2')
  assert.equal(resolveTocChapterId('missing.xhtml', [{ id: 'c1', href: 'text/c1.xhtml' }]), '')
  assert.equal(computeOverallPercent(4, 1, 0.5), 0.375)
  assert.equal(computeOverallPercent(4, 10, 2), 1)
})

test('resolveContentLink 解析 EPUB 目录页/正文内的相对链接', () => {
  const chapters = [
    { id: 'pg-header', href: '4682337957328675913_2600-h-0.htm.xhtml' },
    { id: 'item4', href: '4682337957328675913_2600-h-1.htm.xhtml' },
    { id: 'nested', href: 'Text/part1/ch2.xhtml' },
  ]
  assert.deepEqual(
    resolveContentLink('4682337957328675913_2600-h-1.htm.xhtml#link2HCH0001', '4682337957328675913_2600-h-0.htm.xhtml', chapters),
    { kind: 'chapter', chapterId: 'item4', anchor: 'link2HCH0001' },
  )
  // 同书同章节仅锚点
  assert.deepEqual(
    resolveContentLink('4682337957328675913_2600-h-0.htm.xhtml#pgepubid00001', '4682337957328675913_2600-h-0.htm.xhtml', chapters),
    { kind: 'fragment', anchor: 'pgepubid00001' },
  )
  assert.deepEqual(resolveContentLink('#pg-header', 'x.xhtml', chapters), { kind: 'fragment', anchor: 'pg-header' })
  // 相对路径解析
  assert.deepEqual(
    resolveContentLink('ch2.xhtml#sec1', 'Text/part1/contents.xhtml', chapters),
    { kind: 'chapter', chapterId: 'nested', anchor: 'sec1' },
  )
  // URL 编码与外部/危险协议
  assert.deepEqual(
    resolveContentLink('Text/part1/ch2.xhtml#%E7%AC%AC%E4%B8%80%E8%8A%82', 'index.xhtml', chapters),
    { kind: 'chapter', chapterId: 'nested', anchor: '第一节' },
  )
  assert.equal(resolveContentLink('https://example.com/a', 'x.xhtml', chapters).kind, 'external')
  assert.equal(resolveContentLink('mailto:a@b.com', 'x.xhtml', chapters).kind, 'external')
  assert.equal(resolveContentLink('javascript:alert(1)', 'x.xhtml', chapters).kind, 'none')
  assert.equal(resolveContentLink('/api/library/books/1/resources/a.jpg', 'x.xhtml', chapters).kind, 'none')
  assert.equal(resolveContentLink('other.xhtml', 'x.xhtml', chapters).kind, 'none')
})

test('readerReducer 加载 / 章节 / 模式 / 批注 / 抽屉不可变更新', () => {
  const s0 = initialReaderState
  assert.equal(s0.status, 'loading')
  assert.equal(s0.mode, 'paged')

  const s1 = readerReducer(s0, { type: READER_ACTIONS.LOAD_START })
  assert.notEqual(s1, s0)
  assert.equal(s1.status, 'loading')

  const manifest = { format: 'EPUB', chapters: [{ id: 'c1', title: '第一章', href: 'text/c1.xhtml' }] }
  const chapter = { chapter_id: 'c1', title: '第一章', cfi_base: 'epubcfi(/6/4[c1]!/4)', content: '<p>x</p>', text: 'x' }
  const annotations = [{ id: 1, text_excerpt: 'x', color: 'yellow' }]
  const s2 = readerReducer(s1, {
    type: READER_ACTIONS.LOAD_READY,
    book: { id: 7, title: '三体' },
    manifest,
    chapters: manifest.chapters,
    format: 'EPUB',
    chapter,
    chapterId: 'c1',
    annotations,
    progress: { chapter_id: 'c1', percent: 0.4 },
  })
  assert.equal(s2.status, 'ready')
  assert.equal(s2.book.title, '三体')
  assert.equal(s2.chapterId, 'c1')
  assert.equal(s2.chapter, chapter)
  assert.equal(s2.format, 'EPUB')
  assert.equal(s2.percent, 0.4)
  assert.equal(s2.annotations, annotations)
  assert.equal(s1.status, 'loading') // 不修改旧状态

  const s3 = readerReducer(s2, { type: READER_ACTIONS.CHAPTER_START, chapterId: 'c2' })
  assert.equal(s3.busy, true)
  assert.equal(s3.chapterId, 'c2')

  const chapter2 = { chapter_id: 'c2', title: '第二章', cfi_base: 'epubcfi(/6/6[c2]!/4)', content: '<p>y</p>', text: 'y' }
  const s4 = readerReducer(s3, { type: READER_ACTIONS.CHAPTER_SUCCESS, chapter: chapter2 })
  assert.equal(s4.busy, false)
  assert.equal(s4.chapter, chapter2)
  assert.equal(s4.cfi, 'epubcfi(/6/6[c2]!/4)')
  assert.equal(s3.chapter, chapter) // 旧状态未被修改

  const s5 = readerReducer(s4, { type: READER_ACTIONS.SET_CFI, cfi: 'ariadne:c2:10', percent: 0.66 })
  assert.equal(s5.cfi, 'ariadne:c2:10')
  assert.equal(s5.percent, 0.66)
  assert.equal(readerReducer(s5, { type: READER_ACTIONS.SET_CFI, cfi: 'x', percent: 2 }).percent, 1)

  const s6 = readerReducer(s5, { type: READER_ACTIONS.SET_MODE, mode: 'scroll' })
  assert.equal(s6.mode, 'scroll')
  assert.equal(readerReducer(s6, { type: READER_ACTIONS.SET_MODE, mode: 'nonsense' }).mode, 'paged')

  const ann2 = { id: 2, text_excerpt: 'y', color: 'green', note: 'n' }
  const s7 = readerReducer(s6, { type: READER_ACTIONS.ADD_ANNOTATION, annotation: ann2 })
  assert.equal(s7.annotations.length, 2)
  const s8 = readerReducer(s7, { type: READER_ACTIONS.REMOVE_ANNOTATION, id: 1 })
  assert.deepEqual(s8.annotations.map(a => a.id), [2])

  const sel = { text: 'y', anchor: 'ariadne:c2:0', citation: 'calibre://7#ariadne:c2:0', x: 10, y: 20 }
  const s9 = readerReducer(s8, { type: READER_ACTIONS.SET_SELECTION, selection: sel })
  assert.deepEqual(s9.selection, sel)
  const s10 = readerReducer(s9, { type: READER_ACTIONS.OPEN_DRAWER_WITH_SELECTION, selection: sel })
  assert.equal(s10.drawerOpen, true)
  assert.equal(s10.selection.text, 'y')
  const s11 = readerReducer(s10, { type: READER_ACTIONS.SET_DRAWER_OPEN, open: false })
  assert.equal(s11.drawerOpen, false)

  const s12 = readerReducer(s11, { type: READER_ACTIONS.LOAD_ERROR, error: 'boom' })
  assert.equal(s12.status, 'error')
  assert.equal(s12.error, 'boom')

  const same = readerReducer(s12, { type: 'UNKNOWN_ACTION' })
  assert.equal(same, s12)
})

test('libraryUtils：DSL 组合、列表、筛选与导入反馈', () => {
  assert.equal(dslQuote('a"b\\c'), '"a\\"b\\\\c"')
  assert.equal(composeLibraryQuery('', {}), '')
  assert.equal(
    composeLibraryQuery('author:刘慈欣 or author:刘宇昆', { tag: '科幻', format: 'EPUB' }),
    '(author:刘慈欣 or author:刘宇昆) and tag:"科幻" and format:"EPUB"',
  )
  assert.equal(composeLibraryQuery('text:三体', {}), 'text:三体')

  assert.deepEqual(splitListInput('A, A，B; C；'), ['A', 'B', 'C'])
  assert.equal(joinListInput(['A', 'B']), 'A, B')

  const opts = collectFilterOptions([
    { authors: ['B', 'A'], tags: ['x'], series: { name: 'S' }, formats: ['EPUB', 'PDF'] },
    { authors: ['A'], tags: ['y', 'x'], series: null, formats: ['epub', 'TXT'] },
  ])
  assert.deepEqual(opts.authors, ['A', 'B'])
  assert.deepEqual(opts.tags, ['x', 'y'])
  assert.deepEqual(opts.series, ['S'])
  assert.deepEqual(opts.formats, ['EPUB', 'PDF', 'TXT'])

  assert.match(importStatusMessage({ status: 'imported', book_id: 3 }), /已导入新书目 #3/)
  assert.match(importStatusMessage({ status: 'merged', book_id: 3 }), /已合并到已有书目 #3/)
  assert.match(importStatusMessage({ status: 'duplicate', book_id: 3, duplicate_of: 2 }), /重复文件.*#2/)

  const form = formFromBookDetail({
    title: 'T', authors: ['A', 'B'], tags: ['x'], series: { name: 'S', index: 2 },
    publisher: 'P', pubdate: '2024-01-02T00:00:00Z', language: 'zh', isbn: '9780306406157',
    rating: 4, comments: 'C',
  })
  assert.equal(form.authors, 'A, B')
  const patch = buildPatchFromForm(form)
  assert.deepEqual(patch.authors, ['A', 'B'])
  assert.deepEqual(patch.series, { name: 'S', index: 2 })
  assert.equal(patch.pubdate, '2024-01-02')
  assert.equal(patch.isbn, '9780306406157')
  assert.equal(buildPatchFromForm({ ...form, seriesName: '', pubdate: '', isbn: '' }).series, null)
  assert.equal(buildPatchFromForm({ ...form, seriesName: '', pubdate: '', isbn: '' }).isbn, null)

  const filled = candidateToFormPatch({
    title: 'C', authors: ['X', 'Y'], tags: ['t'], publisher: 'P',
    pubdate: '2020-05-06T00:00:00Z', language: 'en', isbn: '9780306406157', rating: 4,
  })
  assert.equal(filled.title, 'C')
  assert.equal(filled.authors, 'X, Y')
  assert.equal(filled.pubdate, '2020-05-06')
  assert.equal(filled.rating, '4')
})
