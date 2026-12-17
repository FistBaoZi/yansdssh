import { useCallback, useEffect, useRef, useState } from 'react'
import { ChevronRight, Clock, Power, Search, ShieldAlert } from 'lucide-react'
import { errorText, monitorClock, type BootHistory, type LoginHistory } from './api'
import { LoginActions, LoginBlock, SuspectList, type Firewall } from './Firewall'

// This state belongs to one open dialog, keyed by the live SSH connection.
// Once requested, a report stays available when switching pages until close.
export function useHistory<T>(active:boolean,id:string,read:(id:string)=>Promise<T>){
  const [data,setData]=useState<T>()
  const [error,setError]=useState('')
  const [time,setTime]=useState('')
  const [loading,setLoading]=useState(false)
  const pending=useRef(false)
  const refresh=useCallback(async()=>{
    if(pending.current)return
    pending.current=true
    setLoading(true)
    setError('')
    try{
      setData(await read(id))
      setTime(monitorClock.format())
    }catch(e){
      setError(errorText(e))
    }finally{
      pending.current=false
      setLoading(false)
    }
  },[id,read])
  useEffect(()=>{
    if(active&&!data&&!error)void refresh()
  },[active,data,error,refresh])
  return {data,error,time,loading,refresh}
}

const sections:Record<string,[string,string?]>={
  events:['开关机记录','reboot 表示启动，shutdown 表示关机。仅凭缺少关机记录无法判断重启原因。'],
  boots:['历次启动的日志范围','0 表示本次启动，-1 表示上次启动。时间为每次启动的首条和末条日志时间。'],
  previous:['上次启动的末尾日志'],
  kernel:['上次启动的内核异常线索','关键词匹配可辅助排查内存不足、内核故障或过热等问题，需结合重启前后的日志判断。'],
  automatic:['APT 自动重启设置','引号内是服务器的原始配置。换算后的时间仅供对照，实际是否重启取决于更新和配置。'],
  upgrades:['自动更新中的重启记录']
}

function HistoryOrigin({session,timezone}:{session:string;timezone:string}){
  return <div className="history-origin">
    <span className="monitor-host" title={session}>{session}</span>
    <small>服务器原时区 {timezone||'未知'}</small>
    <b>北京时间（UTC+8）</b>
  </div>
}

export function BootReport({data}:{data:BootHistory}){
  return <>
    <HistoryOrigin session={data.session} timezone={data.timezone}/>
    <div className="boot-times">
      <div><h3><Power/>最近开机时间</h3><b>{data.bootTime||'未获取到'}</b></div>
      <div><h3><Clock/>服务器当前时间</h3><b>{data.serverTime||'未获取到'}</b></div>
    </div>
    {data.sections?.map(({key,lines,notice})=>{
      const [label,guide]=sections[key]??[key]
      return <details key={key} className="boot-section" open={key==='events'}>
        <summary><ChevronRight/>{label}<small>{lines?.length?lines.length+' 行':notice?'查看提示':'无记录'}</small></summary>
        {notice&&<p className="history-notice">{notice}</p>}
        {lines?.length?<>
          {guide&&<p>{guide}</p>}
          <pre tabIndex={0} aria-label={label} dir="ltr">{lines.join('\n')}</pre>
        </>:!notice&&<p>暂无相关记录。</p>}
      </details>
    })}
  </>
}

const filters=['全部','成功','失败','无效账号'] as const
const resultNames={accepted:'成功',failed:'失败',invalid:'无效账号'}
const methods=new Map([['password','密码'],['publickey','公钥'],['pam','PAM'],['keyboard-interactive/pam','交互式 / PAM']])

export function LoginReport({data,suspects,setSuspects,firewall}:{
  data:LoginHistory;suspects:boolean;setSuspects:(v:boolean)=>void;firewall:Firewall
}){
  const [result,setResult]=useState<typeof filters[number]>('全部')
  const [query,setQuery]=useState('')
  const search=query.trim().toLowerCase()
  const attempts=data.attempts??[]
  const sources=data.suspects??[]
  // A filter can hide a successful login from the same IP.
  const successes=new Map<string,number>()
  for(const a of attempts){
    if(a.result==='accepted')successes.set(a.source,(successes.get(a.source)??0)+1)
  }
  const marked=new Set(sources.map(row=>row.source))
  const matchingSources=sources.filter(row=>row.source.includes(search)||row.users?.some(user=>user.toLowerCase().includes(search)))
  const matches=attempts.filter(a=>a.user.toLowerCase().includes(search)||a.source.toLowerCase().includes(search))
  const success=matches.filter(a=>a.result==='accepted').length
  const invalid=matches.filter(a=>a.result==='invalid')
  const counts=[matches.length,success,matches.length-success,invalid.length]
  const rows=result==='无效账号'?invalid:matches.filter(a=>result==='全部'||(result==='成功')===(a.result==='accepted'))
  const batch=suspects?'suspects':result==='成功'?undefined:'invalid'
  const targets=suspects?matchingSources:invalid.map(({source})=>({source,successes:successes.get(source)??0}))
  return <>
    <HistoryOrigin session={data.session} timezone={data.timezone}/>
    {data.notice&&<p className="history-notice">{data.notice}</p>}
    <div className="auto-block">
      <button role="switch" aria-label="自动封禁" aria-checked={firewall.enabled} aria-describedby="auto-block-guide"
        disabled={firewall.loading||firewall.writing||!!firewall.prompt} onClick={firewall.toggleAutoBlock}
        title="按服务器保存。关闭后保留已有封禁。">
        <span/>自动封禁{firewall.enabled?'已开启':'已关闭'}
      </button>
      <small id="auto-block-guide">开启后仅在 SSH 登录页每 30 秒检查。最近 10 分钟失败至少 5 次且近期无成功登录的 IP 才会自动封禁。</small>
    </div>
    <div className="login-tools">
      <div className="segment" role="group" aria-label="登录结果">
        {filters.map((name,i)=><button key={name} disabled={firewall.writing} aria-pressed={!suspects&&result===name} onClick={()=>{setSuspects(false);setResult(name)}}>
          {name} {counts[i]}
        </button>)}
        <button className="suspect-filter" disabled={firewall.writing} aria-pressed={suspects}
          onClick={()=>setSuspects(true)}><ShieldAlert/>疑似暴力破解 {matchingSources.length}</button>
      </div>
      <label><Search/><input type="search" aria-label="搜索账号或来源 IP" placeholder="搜索账号或来源 IP"
        disabled={firewall.writing} spellCheck={false} autoComplete="off" value={query} onChange={e=>setQuery(e.target.value)}/></label>
    </div>
    {suspects?<small>最近 200 条记录中，同一 IP 在任意 10 分钟内至少失败 5 次（含无效账号）即标记。</small>:
      <small>{data.source&&data.source+' · '}最多显示最近 200 次，失败含无效账号。账号和 IP 无法确认操作者身份。
        {data.source==='/var/log/auth.log'&&'缺失年份按服务器日期推算。'}</small>}
    <LoginActions kind={batch} rows={targets} firewall={firewall} filtered={!!search}/>
    {suspects?<SuspectList rows={matchingSources} firewall={firewall} filtered={!!search}/>:
      <div className="report-scroll" key={result+':'+search}>
      {rows.length?<table className="login-table attempts" aria-label="SSH 登录尝试">
        <thead><tr><th>登录时间（北京时间）</th><th>账号</th><th>来源 IP</th><th>认证方式</th><th>结果</th><th>UFW 操作</th></tr></thead>
        <tbody>{rows.map((a,index)=><tr key={index}>
          <td dir="ltr">{a.time}</td><td><bdi>{a.user||'—'}</bdi></td><td dir="ltr">{a.source||'—'}
            {marked.has(a.source)&&<button className="marked-ip" disabled={firewall.writing} title="疑似暴力破解，查看该来源" aria-label={'查看疑似暴力破解来源 '+a.source}
              onClick={()=>{setQuery(a.source);setSuspects(true)}}><ShieldAlert/></button>}</td>
          <td>{methods.get(a.method)??(a.method||'—')}</td><td data-result={a.result}>{resultNames[a.result]}</td>
          <td><LoginBlock source={a.source} successes={successes.get(a.source)??0} firewall={firewall}/></td>
        </tr>)}</tbody>
      </table>:<p className="empty-note" role="status">{attempts.length?'没有符合筛选条件的登录记录。':'在可读取的日志中未找到 SSH 登录记录。'}</p>}
      </div>}
  </>
}
