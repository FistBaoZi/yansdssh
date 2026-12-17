import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Activity, ArrowDown, ArrowUp, BrickWall, CircleAlert, Cpu, HardDrive, History, LoaderCircle, MemoryStick, RefreshCw, Network, ShieldCheck } from 'lucide-react'
import { api, bytes, errorText, monitorClock } from './api'
import { Dialog, Question } from './Dialogs'
import { BootReport, LoginReport, useHistory } from './ServerHistory'
import { FirewallPanel, useFirewall } from './Firewall'
import './monitor.css'

type Usage={used:number;total:number}
type Rates={upload:number;download:number}
type Sample={session:string;cpu:number;memory:Usage;disks:(Usage&{mount:string})[];network?:Rates|null}
type Reading={id:string;sample?:Sample;time?:string;error?:string}
const metricsAPI=api as typeof api & {ServerMetrics:(id:string)=>Promise<Sample>}
const percent=(u:Usage)=>100*u.used/u.total
const capacity=(u:Usage)=>bytes(u.used)+' / '+bytes(u.total)
const level=(value:number)=>value>=90?'high':value>=75?'warm':'normal'
const interval=5000

// A pane and its detail dialog share the same poller. Rapid tab switches
// must not open another SSH channel while the previous sample is pending.
export function useServerMonitor(id:string,active:boolean){
  const [open,setOpen]=useState(false)
  const [reading,setReading]=useState<Reading>({id})
  const [loading,setLoading]=useState(false)
  const pending=useRef<{id:string;promise:Promise<Sample>}|null>(null)
  const refreshNow=useRef<()=>void>(()=>{})

  useEffect(()=>{
    setOpen(false)
    if(!active)return
    let disposed=false,busy=false,timer=0
    async function refresh(){
      if(busy||disposed||document.hidden)return
      window.clearTimeout(timer)
      busy=true
      const start=Date.now()
      setLoading(true)
      let delay=interval
      try{
        if(pending.current?.id!==id){
          const promise=metricsAPI.ServerMetrics(id).finally(()=>{
            if(pending.current?.promise===promise)pending.current=null
          })
          pending.current={id,promise}
        }
        const sample=await pending.current.promise
        if(disposed)return
        setReading({id,sample,time:monitorClock.format()})
      }catch(e){
        if(disposed)return
        delay=60000
        setReading(prev=>({...(prev.id===id?prev:{id}),error:errorText(e)}))
      }finally{
        busy=false
        if(!disposed){
          setLoading(false)
          if(!document.hidden)timer=window.setTimeout(refresh,Math.max(1000,delay-(Date.now()-start)))
        }
      }
    }
    refreshNow.current=refresh
    function toggle(){
      window.clearTimeout(timer)
      if(!document.hidden)void refresh()
    }
    document.addEventListener('visibilitychange',toggle)
    void refresh()
    return ()=>{
      disposed=true
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange',toggle)
    }
  },[id,active])

  const current:Reading=reading.id===id?reading:{id}
  return {...current,loading,open:active&&open,setOpen,refresh:()=>refreshNow.current()}
}

type MonitorProps={monitor:ReturnType<typeof useServerMonitor>}

export function MonitorButton({monitor}:MonitorProps){
  return <>
    <button type="button" title="服务器监控" aria-haspopup="dialog" className="icon" onClick={()=>monitor.setOpen(true)}><Activity/></button>
    {monitor.open&&createPortal(<ServerMonitor key={monitor.id} monitor={monitor}/>,document.body)}
  </>
}

function Metric({icon:Icon,label,value}:{icon:typeof Cpu;label:string;value?:number}){
  return <span className="monitor-stat" data-level={level(value??0)}>
    <Icon aria-hidden="true"/><span className="metric-label">{label}</span>
    <span className="metric-bar" aria-hidden="true"><i style={{width:(value??0)+'%'}}/></span>
    {value==null?'—':<><b>{value.toFixed(1)}%</b><b className="compact">{Math.round(value)}%</b></>}
  </span>
}

function rate(value?:number){
  return value==null?'—':bytes(Math.round(value))+'/s'
}

function NetworkRates({network}:{network:Sample['network']}){
  return <span className="network-rates">
    <span className="net-up"><ArrowUp aria-hidden="true"/><span>上行</span><b>{rate(network?.upload)}</b></span>
    <span className="net-down"><ArrowDown aria-hidden="true"/><span>下行</span><b>{rate(network?.download)}</b></span>
  </span>
}

export function MonitorSummary({monitor}:MonitorProps){
  const {sample,error}=monitor
  const disk=sample?.disks.find(d=>d.mount==='/')??sample?.disks[0]
  const details=error||(sample?[
    'CPU '+sample.cpu.toFixed(1)+'%',
    '内存 '+percent(sample.memory).toFixed(1)+'%（'+capacity(sample.memory)+'）',
    disk?'磁盘 '+disk.mount+'　'+percent(disk).toFixed(1)+'%（'+capacity(disk)+'）':'未获取到磁盘信息',
    sample.network?'上行 '+rate(sample.network.upload)+'　下行 '+rate(sample.network.download):'网络速率不可用',
  ].join('　·　'):'正在采样')
  return <button type="button" className="monitor-strip" title={details+'\n点击查看服务器监控'} aria-label={'服务器监控，'+details}
    aria-haspopup="dialog" onClick={()=>monitor.setOpen(true)}>
    {error?<><CircleAlert/>监控不可用</>:sample?<>
      <Metric icon={Cpu} label="CPU" value={sample.cpu}/>
      <Metric icon={MemoryStick} label="内存" value={percent(sample.memory)}/>
      <Metric icon={HardDrive} label="磁盘" value={disk?percent(disk):undefined}/>
      <NetworkRates network={sample.network}/>
    </>:<><LoaderCircle className="spin"/>正在采样</>}
  </button>
}

function Meter({label,value}:{label:string;value:number}){
  return <div className="monitor-meter" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100}
    aria-valuenow={Number(value.toFixed(1))} data-level={level(value)}>
    <div style={{width:value+'%'}}/>
  </div>
}

function ServerMonitor({monitor}:MonitorProps){
  const [page,setPage]=useState<'live'|'boot'|'login'|'ufw'>('live')
  const [suspects,setSuspects]=useState(false)
  const boot=useHistory(page==='boot',monitor.id,api.BootHistory)
  const login=useHistory(page==='login',monitor.id,api.LoginHistory)
  const showFirewall=page==='ufw'||(page==='login'&&suspects)
  const firewall=useFirewall(showFirewall,monitor.id)
  const report=page==='live'?monitor:page==='boot'?boot:page==='login'?login:firewall
  const {time,error}=report
  const loading=report.loading||(showFirewall&&firewall.loading)
  function refresh(){
    void report.refresh()
    if(page==='login'&&suspects)void firewall.refresh()
  }
  const {sample}=monitor
  const close=()=>{if(!firewall.writing)monitor.setOpen(false)}
  return <><Dialog title="服务器监控" icon={<Activity/>} close={close} kind={page==='live'?'server-monitor':'server-monitor history-monitor'}>
    <div className="segment monitor-pages" role="group" aria-label="监控内容">
      <button disabled={firewall.writing} data-initial aria-pressed={page==='live'} onClick={()=>setPage('live')}><Activity/>实时状态</button>
      <button disabled={firewall.writing} aria-pressed={page==='boot'} onClick={()=>setPage('boot')}><History/>重启排查</button>
      <button disabled={firewall.writing} aria-pressed={page==='login'} onClick={()=>setPage('login')}><ShieldCheck/>SSH 登录</button>
      <button disabled={firewall.writing} aria-pressed={page==='ufw'} onClick={()=>setPage('ufw')}><BrickWall/>UFW 管理</button>
    </div>
    <div className={'monitor-scroll'+(page==='login'||page==='ufw'?' monitor-list':'')} key={page}>
      {page==='live'&&sample?.session&&<div className="monitor-host" title={sample.session}>{sample.session}</div>}
      {page!=='ufw'&&error&&<div role="alert" className="monitor-error"><CircleAlert/><div>{error}</div></div>}
      {page!=='ufw'&&loading&&!(page==='live'?sample:page==='boot'?boot.data:login.data)&&<div role="status" className="monitor-loading">
        <LoaderCircle className="spin"/>正在读取{page==='live'?' Linux 服务器状态':page==='boot'?'启动和系统日志':' SSH 登录记录'}…
      </div>}
      {page==='boot'&&boot.data&&<BootReport data={boot.data}/>}
      {page==='login'&&login.data&&<LoginReport data={login.data} suspects={suspects} setSuspects={setSuspects}
        firewall={firewall} stale={login.loading||!!login.error}/>}
      {page==='ufw'&&<FirewallPanel firewall={firewall} attempts={login.data?.attempts??[]}/>}
      {page==='live'&&sample&&<>
        <div className="monitor-summary">
          <div>
            <h3><Cpu/>CPU 使用率</h3>
            <strong>{sample.cpu.toFixed(1)}%</strong>
            <Meter label="CPU 使用率" value={sample.cpu}/>
            <small>过去 1 秒的平均值</small>
          </div>
          <div>
            <h3><MemoryStick/>内存使用率</h3>
            <strong>{percent(sample.memory).toFixed(1)}%</strong>
            <Meter label="内存使用率" value={percent(sample.memory)}/>
            <small>{capacity(sample.memory)}</small>
          </div>
        </div>
        <h3 className="monitor-storage"><Network/>网络速率<small>非回环网卡合计 · 约 1 秒平均</small></h3>
        {sample.network?<NetworkRates network={sample.network}/>:
          <p className="hint">网络速率不可用，请检查服务器的网卡和 /proc/net/dev 读取权限。</p>}
        <h3 className="monitor-storage"><HardDrive/>磁盘空间<small>已用 / 总量</small></h3>
        {sample.disks.map(d=><div key={d.mount} className="monitor-disk">
          <div><code title={d.mount}>{d.mount}</code><small>{capacity(d)}</small><b>{percent(d).toFixed(1)}%</b></div>
          <Meter label={d.mount+' 磁盘使用率'} value={percent(d)}/>
        </div>)}
        {!sample.disks.length&&<p className="hint">未获取到磁盘信息，请检查服务器上的 df 命令。</p>}
      </>}
    </div>
    <footer>
      <div className="monitor-state" role="status">
        {time&&<span>北京时间 {time} 更新</span>}
        {page==='live'?(error?'每分钟自动重试':'每 5 秒自动刷新'):'按需读取，可手动刷新'}
      </div>
      <button className="secondary" disabled={loading||firewall.writing} onClick={refresh}>
        <RefreshCw className={loading?'spin':''}/>{error||(showFirewall&&firewall.error)?'重试':'刷新'}
      </button>
      <button className="primary" onClick={close} disabled={firewall.writing}>完成</button>
    </footer>
  </Dialog>
  {firewall.prompt&&<Question item={firewall.prompt} answer={firewall.prompt.answer!}/>}</>
}
