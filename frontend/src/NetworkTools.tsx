import { useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { Activity, Check, CircleAlert, LoaderCircle, Network, Radio, Server, X } from 'lucide-react'
import { api, errorText, type PingResult, type PortScanResult } from './api'
import { Dialog } from './Dialogs'
import './networkTools.css'

type ToolProps = { close: () => void }

export function NetworkToolsButton() {
  const [open, setOpen] = useState(false)
  return <>
    <button className="icon" title="网络工具" aria-label="网络工具" onClick={() => setOpen(true)}><Network /></button>
    {open && createPortal(<NetworkToolsDialog close={() => setOpen(false)} />, document.body)}
  </>
}

function NetworkToolsDialog({ close }: ToolProps) {
  const [page, setPage] = useState<'ping' | 'ports'>('ping')
  const [host, setHost] = useState('')
  const [count, setCount] = useState(4)
  const [timeout, setTimeoutValue] = useState(2000)
  const [ports, setPorts] = useState('22,80,443,3389,8080')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [ping, setPing] = useState<PingResult>()
  const [scan, setScan] = useState<PortScanResult>()

  async function run(e: FormEvent) {
    e.preventDefault()
    if (!host.trim()) { setError('请输入主机地址'); return }
    setError('')
    setBusy(true)
    try {
      if (page === 'ping') {
        setPing(await api.NetworkPing(host.trim(), count, timeout))
      } else {
        setScan(await api.NetworkPortScan(host.trim(), ports, timeout))
      }
    } catch (e) { setError(errorText(e)) }
    finally { setBusy(false) }
  }

  return <Dialog title="网络工具" icon={<Network />} close={() => { if (!busy) close() }} kind="network-tools">
    <div className="segment network-segment">
      <button type="button" aria-pressed={page === 'ping'} onClick={() => { setPage('ping'); setError('') }}><Activity /> Ping</button>
      <button type="button" aria-pressed={page === 'ports'} onClick={() => { setPage('ports'); setError('') }}><Radio /> 端口扫描</button>
    </div>
    <form onSubmit={run} autoComplete="off">
      <div className="form-body network-body">
        <div className="form-row network-fields">
          <label>主机地址<input data-initial value={host} onChange={e => setHost(e.target.value)} placeholder="主机名或 IP 地址" spellCheck={false} /></label>
          <label>超时（毫秒）<input type="number" min="50" max="30000" value={timeout} onChange={e => setTimeoutValue(Number(e.target.value))} /></label>
        </div>
        {page === 'ping' ? <label>发送次数<input type="number" min="1" max="10" value={count} onChange={e => setCount(Number(e.target.value))} /></label> :
          <label>端口或范围<input value={ports} onChange={e => setPorts(e.target.value)} placeholder="例如 22,80,443 或 1-1024" spellCheck={false} /><small className="hint">支持逗号分隔和范围，一次最多扫描 4096 个端口。</small></label>}
        {error && <div className="error" role="alert"><CircleAlert />{error}</div>}
        {page === 'ping' && ping && <PingView result={ping} />}
        {page === 'ports' && scan && <PortView result={scan} />}
      </div>
      <footer><button type="button" className="secondary" onClick={close} disabled={busy}>关闭</button><button className="primary" disabled={busy}>{busy && <LoaderCircle className="spin" />}{busy ? '检测中…' : page === 'ping' ? '开始 Ping' : '开始扫描'}</button></footer>
    </form>
  </Dialog>
}

function PingView({ result }: { result: PingResult }) {
  const latency = (value: number) => result.received ? `${value.toFixed(1)} ms` : '—'
  return <div className="network-result">
    <div className="network-result-head"><span><Server />{result.host}{result.address && result.address !== result.host ? `（${result.address}）` : ''}</span><b className={result.received ? 'ok' : 'bad'}>{result.received}/{result.sent} 回复</b></div>
    <div className="network-stats"><span>丢包 <b>{result.loss.toFixed(0)}%</b></span><span>最小 <b>{latency(result.minLatency)}</b></span><span>平均 <b>{latency(result.averageLatency)}</b></span><span>最大 <b>{latency(result.maxLatency)}</b></span></div>
    <div className="network-replies">{result.replies.map(r => <div key={r.sequence} className={r.success ? 'ok' : 'bad'}>{r.success ? <Check /> : <X />} #{r.sequence} {r.success ? `${r.latency.toFixed(1)} ms` : r.message}</div>)}</div>
  </div>
}

function PortView({ result }: { result: PortScanResult }) {
  return <div className="network-result"><div className="network-result-head"><span><Server />{result.host}</span><b>{result.openCount} 个开放端口 · {result.duration.toFixed(0)} ms</b></div>
    <div className="port-grid"><div className="port-grid-head"><span>端口</span><span>服务</span><span>状态</span><span>延迟</span></div>
      {result.ports.map(p => <div className="port-grid-row" key={p.port}><code>{p.port}</code><span>{p.service || '—'}</span><span className={p.open ? 'ok' : 'closed'}>{p.open ? <><Check />开放</> : '关闭'}</span><span>{p.latency.toFixed(1)} ms</span></div>)}
    </div>
  </div>
}
