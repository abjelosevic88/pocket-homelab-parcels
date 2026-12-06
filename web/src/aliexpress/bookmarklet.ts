// The bookmark a person drags to their bookmarks bar, once. It holds no
// reading code: it opens this Pocket Parcels, says hello, and runs what
// Parcels sends back (agent.js). So a fix to the reader reaches everyone the
// moment Parcels is updated, and nobody is asked to drag the bookmark again.
//
// It listens only to the window it opened and only on this Parcels' address
// (which is written into it), so no other page can hand it code.
import agent from './agent.js?raw'

export const AGENT_CODE: string = agent
export const BOOKMARK_VERSION = 3

export function bookmarklet(origin: string): string {
  const code = `(function(){var B=${JSON.stringify(origin)},K='__pocketParcels',w=window.open(B+'/import/aliexpress?from=page','pocket-parcels-import');
if(!w){alert('Pocket Parcels: allow pop-ups for this page, then click again.');return}
if(window[K])window.removeEventListener('message',window[K]);
var hs=[],port={origin:B,post:function(m){w.postMessage(m,B)},on:function(f){hs.push(f)}};
window[K]=function(e){if(e.source!==w||e.origin!==B)return;var d=e.data;
if(d==='pocket-parcels-ready')port.post({kind:'pocket-parcels-hello',v:${BOOKMARK_VERSION},url:location.href});
else if(d&&d.kind==='pocket-parcels-run'){hs=[];try{new Function('port',d.code)(port)}catch(x){port.post({kind:'pocket-parcels-error',error:String(x)})}}
else hs.forEach(function(f){try{f(d)}catch(x){}})};
window.addEventListener('message',window[K])})()`
  return 'javascript:' + encodeURIComponent(code.replace(/\n/g, ''))
}
