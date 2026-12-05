// Import: every place Parcels can bring orders in from, one tile each. The
// list is lib/imports.ts; shipping emails from Pocket Mail are shown too,
// since they bring parcels in by themselves.
import { Link } from 'react-router-dom'
import { useApp } from '../lib/app-context'
import { IMPORT_SOURCES } from '../lib/imports'
import { Icon } from '../components/icons'

export default function Import() {
  const { settings } = useApp()
  const mailOn = !!settings?.mail_configured
  return (
    <div className="stack loose">
      <div className="page-header">
        <div className="grow"><h1>Import</h1><div className="sub">Bring in your orders from a shop in one go instead of adding parcels one by one. Run an import again any time; only what is new is added.</div></div>
      </div>
      <div className="tiles import-tiles">
        {IMPORT_SOURCES.map(s => (
          <Link key={s.id} to={s.to} className="tile import-tile" style={{ '--tile': s.color } as React.CSSProperties}>
            <span className="tile-main"><span className="tile-ico lg"><Icon name={s.icon} size={17} /></span><span className="tile-name grow">{s.name}</span><Icon name="chevron-right" size={15} /></span>
            <span className="muted small">{s.what}</span>
          </Link>
        ))}
        <Link to={mailOn ? '/email' : '/settings/apps'} className="tile import-tile" style={{ '--tile': 'var(--accent)' } as React.CSSProperties}>
          <span className="tile-main"><span className="tile-ico lg"><Icon name="mail" size={17} /></span><span className="tile-name grow">Shipping emails</span><Icon name="chevron-right" size={15} /></span>
          <span className="muted small">{mailOn ? 'Pocket Mail is connected: tracking numbers in your email show up in Found in email by themselves.' : 'Connect Pocket Mail and tracking numbers in your email show up by themselves, from any shop.'}</span>
        </Link>
      </div>
    </div>
  )
}
