export type Profile = {
  id: string; groupId:string; favorite:boolean; name: string; host: string; port: number; username: string; keyPath: string; lastUsed: number; saved?: boolean
}
export type HostKey = { address: string; algorithm: string; fingerprint: string }
export type TextDocument = {content:string; revision:string; encoding:string; eol:string}
export type Group = {id:string;name:string}
export type Library = { groups:Group[]; profiles: Profile[]; recent: Profile[]; trusted: HostKey[] }
export type Job = {
  id: string; session: string; host: string; upload: boolean; local: string; remote: string; folder:boolean; explorer:boolean
  done: number; total: number; resumed?:number; retried?:boolean; state: 'waiting'|'running'|'cancelled'|'success'|'failed'; message: string
}
export type Listing = {
  path:string
  entries: {name:string; isDir:boolean; isLink:boolean; size:number; modified:number; mode:string}[]
}
export type RemoteEntry = Listing['entries'][number] & {dir:string}
export type SearchResult = {entries:RemoteEntry[];skipped:number;limited:boolean}
export type Tab = {
  id:string; profile:Profile; state:'connecting'|'connected'|'retrying'|'closed'; error?:string; wire?:string
}
export type Prompt = {
  id:string; kind:'trust'|'overwrite'|'normal'|'danger'|'paste'; title:string; detail:string; code?:string
  action?:string; answer?:(ok:boolean)=>void
}
export const defaults:Profile={id:'',groupId:'',favorite:false,name:'',host:'',port:22,username:'',keyPath:'',lastUsed:0}
export const initial:Library={groups:[],profiles:[],recent:[],trusted:[]}
export const address=(p:Profile)=> p.username+'@'+(p.host.includes(':')&&!p.host.startsWith('[')?'['+p.host+']':p.host)+':'+p.port
export const inProgress=(job:Job)=>job.state==='running'||job.state==='waiting'
export function bytes(n:number){
  if(n<1024)return n+' B'
  const i=Math.min(Math.floor(Math.log(n)/Math.log(1024)),4)
  return (n/1024**i).toFixed(1)+' '+['B','KB','MB','GB','TB'][i]
}
export function readableTime(n:number) {
  const date=new Date(n)
  const today=new Date().toDateString()===date.toDateString()
  return (today?'今天':date.toLocaleDateString('zh-CN',{month:'short',day:'numeric'}))+' '+
    date.toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit',hour12:false})
}
export const errorText=(e:unknown)=>e instanceof Error?e.message:String(e)
export const monitorClock=new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',timeStyle:'medium',hourCycle:'h23'})
export type Notify=(message:string,failure?:boolean)=>void
export type Ask=(request:Omit<Prompt,'id'>)=>Promise<boolean>

export type ConnectionAuth={secret:string;remember:boolean;useSaved:boolean}
export type UpdateStatus={build:string;available:boolean;notes:string}
export type BootHistory={
  session:string; bootTime:string; serverTime:string; timezone:string
  sections:{key:string;lines:string[];notice:string}[]
}
export type LoginHistory={
  session:string; timezone:string; source:string; notice:string
  attempts:{time:string;user:string;source:string;method:string;result:'accepted'|'failed'|'invalid'}[]
  suspects:{source:string;failures:number;peak:number;successes:number;users:string[];lastTime:string}[]
}
export type BlockedIP={source:string;origin:string;time:string}
export type FirewallReport={
  session:string; active:boolean; notice:string; message:string
  clientIP:string; serverIP:string; protectedIPs:string[]
  rules:{source:string;managed:boolean;shadowed:boolean}[]
  lines:string[]; local:BlockedIP[]
}
export type ConfigImportResult={
  profiles:number; groups:number; credentials:number; commands:number; bookmarks:number; skipped:number; conflicts:number
}
interface API {
  BootHistory(id:string):Promise<BootHistory>
  LoginHistory(id:string):Promise<LoginHistory>
  CheckLoginProtection(id:string):Promise<{history:LoginHistory;firewall:FirewallReport;enabled:boolean}>
  SetAutoBlock(id:string,enabled:boolean):Promise<void>
  FirewallStatus(id:string):Promise<FirewallReport>
  SetIPBlocked(id:string,source:string,blocked:boolean):Promise<FirewallReport>
  BlockSuspects(id:string,sources:string[]):Promise<FirewallReport>
  BlockInvalidIPs(id:string,sources:string[],confirmed:string[]):Promise<FirewallReport>
  SyncBlockedIPs(id:string,sources:string[]):Promise<FirewallReport>
  ImportBlockedIPs():Promise<BlockedIP[]|null>
  ExportBlockedIPs():Promise<string>
  ForgetBlockedIP(source:string):Promise<BlockedIP[]>
  CheckForUpdates():Promise<UpdateStatus>
  InstallUpdate(build:string):Promise<void>
  AuthStatus():Promise<{configured:boolean;unlocked:boolean}>
  SetAdminPassword(password:string):Promise<void>
  Unlock(password:string):Promise<void>
  ChangePassword(current:string,next:string):Promise<void>
  ForgetCredential(profileID:string):Promise<void>
  ViewPassword(current:string,profile:Profile):Promise<string>
  ExportPasswords(current:string,exportPassword:string,ids:string[]):Promise<string>
  ExportConfig(current:string,password:string):Promise<string>
  ImportConfig(password:string):Promise<ConfigImportResult|null>
  Logout():Promise<void>
  Library():Promise<Library>
  CreateGroup(name:string):Promise<Group>
  RenameGroup(id:string,name:string):Promise<void>
  DeleteGroup(id:string):Promise<void>
  MoveProfile(id:string,groupId:string):Promise<void>
  SetFavorite(id:string,favorite:boolean):Promise<void>
  SaveProfile(p:Profile):Promise<Profile>
  DeleteProfile(id:string):Promise<void>
  ClearRecent():Promise<void>
  ForgetKey(k:HostKey):Promise<void>
  ConnectTerminal(id:string,p:Profile,auth:ConnectionAuth,cols:number,rows:number):Promise<{profileId:string;message:string;retryable:boolean}>
  Decide(id:string,ok:boolean):Promise<void>
  Ack(id:string,count:number):Promise<void>
  Input(id:string,data:string):Promise<void>
  Resize(id:string,cols:number,rows:number):Promise<void>
  Disconnect(id:string):Promise<void>
  PickKey():Promise<string>
  List(id:string,dir:string):Promise<Listing>
  SearchFiles(id:string,requestID:string,dir:string,query:string):Promise<SearchResult>
  CancelFileSearch(id:string,requestID:string):Promise<void>
  Mkdir(id:string,dir:string,name:string):Promise<void>
  Upload(id:string,dir:string):Promise<void>
  UploadFolder(id:string,dir:string):Promise<void>
  UploadDrop(id:string,dir:string,paths:string[]):Promise<void>
  Download(id:string,dir:string,name:string):Promise<void>
  DownloadFolder(id:string,dir:string,name:string):Promise<void>
  DragOut(id:string,dir:string,name:string,folder:boolean):Promise<boolean>
  ReadText(id:string,dir:string,name:string):Promise<TextDocument>
  SaveText(id:string,dir:string,name:string,content:string,revision:string):Promise<TextDocument>
  EditorOpen(open:boolean):Promise<void>
  CancelTransfer(id:string):Promise<void>
  RetryTransfer(id:string):Promise<void>
  ClearRetryJobs(ids:string[]):Promise<void>
  Exit():Promise<void>
}
interface Runtime {
  OnFileDrop(fn:(x:number,y:number,paths:string[])=>void,useDropTarget?:boolean):void
  OnFileDropOff():void
  EventsOn<T>(name:string, callback:(data:T,retryable?:boolean)=>void):()=>void
  WindowMinimise():void
  WindowToggleMaximise():void
  WindowIsMaximised():Promise<boolean>
  Quit():void
  ClipboardSetText(text:string):Promise<boolean>
  ClipboardGetText():Promise<string>
}
declare global {
  interface Window { go?:{main:{App:API}}; runtime?:Runtime }
}

export const api=window.go?.main.App as API
export const rt=window.runtime
export function on<T>(name:string,fn:(data:T,retryable?:boolean)=>void) {
  return rt?.EventsOn<T>(name,fn)??(()=>{})
}
