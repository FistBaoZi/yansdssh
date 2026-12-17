import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { Activity, CircleAlert, Cpu, HardDrive, LoaderCircle, MemoryStick, RefreshCw } from 'lucide-react'
import { api, bytes, errorText } from './api'
import { Dialog } from './Dialogs'
import './monitor.css'

type Usage={used:number;total:number}
type Sample={session:string;cpu:number;memory:Usage;disks:(Usage&{mount:string})[]}
const monitor=api as typeof api & {ServerMetrics:(id:string)=>Promise<Sample>}
const percent=(u:Usage)=>100*u.used/u.total
const capacity=(u:Usage)=>bytes(u.used)+' / '+bytes(u.total)
const interval=5000

export function MonitorButton({id,visible}:{id:string;visible:boolean}){
  const [open,setOpen]=useState(false)
  useEffect(()=>{if(!visible)setOpen(false)},[visible])
  return <>
    <button type="button" title="服务器监控" className="icon" onClick={()=>setOpen(true)}><Activity/></button>
    {open&&visible&&createPortal(<ServerMonitor key={id} id={id} close={()=>setOpen(false)}/>,document.body)}
  </>
}

function Meter({label,value}:{label:string;value:number}){
  return <div className="monitor-meter" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100}
    aria-valuenow={Number(value.toFixed(1))} data-level={value>=90?'high':value>=75?'warm':'normal'}>
    <div style={{width:value+'%'}}/>
  </div>
}

function ServerMonitor({id,close}:{id:string;close:()=>void}){
  const [sample,setSample]=useState<Sample>()
  const [error,setError]=useState('')
  const [time,setTime]=useState('')
  const [request,setRequest]=useState(0)
  const [loading,setLoading]=useState(true)
  useEffect(()=>{
    let disposed=false, busy=false, timer=0
    async function refresh(){
      if(busy||disposed||document.hidden)return
      busy=true
      const start=Date.now()
      setLoading(true)
      try{
        const current=await monitor.ServerMetrics(id)
        if(disposed)return
        setSample(current)
        setTime(new Date().toLocaleTimeString('zh-CN',{hour12:false}))
        setError('')
        if(!document.hidden)timer=window.setTimeout(refresh,Math.max(1000,interval-(Date.now()-start)))
      }catch(e){
        if(!disposed)setError(errorText(e))
      }finally{
        busy=false
        if(!disposed)setLoading(false)
      }
    }
    const toggle=()=>{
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
  },[id,request])
  return <Dialog title="服务器监控" icon={<Activity/>} close={close} kind="server-monitor">
    <div className="monitor-scroll">
      {sample?.session&&<div className="monitor-host" title={sample.session}>{sample.session}</div>}
      {error&&<div role="alert" className="monitor-error"><CircleAlert/><div>{error}</div></div>}
      {!sample&&loading&&!error&&<div role="status" className="monitor-loading"><LoaderCircle className="spin"/>正在读取 Linux 服务器状态…</div>}
      {sample&&<>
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
        {time&&<span>{time} 更新</span>}
        {error?'自动刷新已暂停':'每 5 秒自动刷新'}
      </div>
      <button className="secondary" disabled={loading} onClick={()=>setRequest(n=>n+1)}>
        <RefreshCw className={loading?'spin':''}/>{error?'重试':'刷新'}
      </button>
      <button className="primary" onClick={close}>完成</button>
    </footer>
  </Dialog>
}
