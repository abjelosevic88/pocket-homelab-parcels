// The places Parcels can bring orders and parcels in from. Each one has its
// own page under /import/<id>; the Import page lists them all. A new shop or
// service is one entry here plus its page and route (main.tsx).
export type ImportSource = {
  id: string
  name: string
  icon: string
  color: string
  // one line: what comes in and how
  what: string
  to: string
}

export const IMPORT_SOURCES: ImportSource[] = [
  {
    id: 'aliexpress', name: 'AliExpress', icon: 'store', color: '#e62e04',
    what: 'Every order on your AliExpress orders page, with one click of a bookmark or by pasting the page. Tracking numbers come from each order’s tracking page.',
    to: '/import/aliexpress',
  },
]
