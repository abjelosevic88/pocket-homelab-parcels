import { useEffect, useState } from 'react'
import { api, V1 } from '../lib/api'
import { Icon } from './icons'

/** What Pocket AI says about the person's Anthropic API key for apps. Pocket
 *  AI runs what an app does by itself only on that key. */
export function useAIKey(): { need: boolean; setupUrl: string } {
  const [state, setState] = useState({ need: false, setupUrl: '' })
  useEffect(() => {
    let live = true
    api.get<{ provider: string; api_key?: boolean; setup_url?: string }>(`${V1}/ai/status`)
      .then(s => { if (live) setState({ need: s.provider === 'pocket' && s.api_key === false, setupUrl: s.setup_url || '' }) })
      .catch(() => {})
    return () => { live = false }
  }, [])
  return state
}

/** A short note next to an automatic feature, with the way to set up a key. */
export function AIKeyNote({ text, setupUrl }: { text: string; setupUrl: string }) {
  return (
    <div className="callout info"><Icon name="info" size={15} /><div>{text}{setupUrl && <> <a href={setupUrl} target="_blank" rel="noreferrer">Set it up →</a></>}</div></div>
  )
}
