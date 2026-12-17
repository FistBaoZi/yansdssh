import type { IBufferCell, IBufferLine, IMarker, ITheme, Terminal } from '@xterm/xterm'

export const terminalTheme={
  background:'#0e1218',foreground:'#d9e4ef',cursor:'#61e2c5',cursorAccent:'#10151b',
  selectionBackground:'#245b60',selectionForeground:'#f6fffe',selectionInactiveBackground:'#27434d',
  black:'#263442',red:'#ff838b',green:'#70dfb3',yellow:'#f6c875',
  blue:'#82b7ff',magenta:'#d6a2ff',cyan:'#69dbe5',white:'#dbe5ef',
  brightBlack:'#8697ac',brightRed:'#ffa19f',brightGreen:'#99f6c4',brightYellow:'#ffe299',
  brightBlue:'#a5caff',brightMagenta:'#ebbaff',brightCyan:'#9ef6f4',brightWhite:'#ffffff'
} satisfies ITheme

type Span={x:number;width:number;foregroundColor:string}
const prompt=/^\[?([\w.-]+@[\w.-]+)(?:[: ]([^\]#$%]*?))?\]?\s*([#$%])(?=\s|$)/d
const token=/(?<=^|[\s="'(])(?:~|\.{1,2})?\/[^\s"'<>()[\],;]+|\b(?:err(?:or)?|fail(?:ed|ure)?|fatal|denied|warn(?:ing)?|success(?:ful)?|succeeded|done|ok)\b|失败|错误|警告|成功/gi
const {blue,green,red,yellow,cyan}=terminalTheme

// Convert JS offsets to terminal columns, including CJK, emoji and combining marks.
// Leave the whole token alone if the server has already styled any of its cells.
function highlights(line:IBufferLine,cols:number,cell:IBufferCell){
  const text=line.translateToString(true,0,cols)
  const spans:Span[]=[]
  let column=0,offset=0
  function paint(start:number,end:number,foregroundColor:string){
    if(end<=start||offset>start||end-start>96)return
    let x=-1
    while(offset<end&&column<cols){
      const c=line.getCell(column,cell)
      if(!c)return
      if(offset===start)x=column
      if(offset>=start&&!c.isAttributeDefault())x=-1
      offset+=c.getChars().length||1
      column+=c.getWidth()||1
    }
    if(x>=0&&offset===end&&column<=cols)spans.push({x,width:column-x,foregroundColor})
  }

  const shell=!line.isWrapped&&prompt.exec(text)
  if(shell){
    for(const [i,color] of [green,blue,yellow].entries()){
      const range=shell.indices?.[i+1]
      if(range)paint(range[0],range[1],color)
    }
    const command=/^\s+([\w.-]+)/.exec(text.slice(shell[0].length))
    if(command){
      const end=shell[0].length+command[0].length
      paint(end-command[1].length,end,cyan)
    }
  }
  for(const match of text.matchAll(token)){
    const word=match[0]
    const path=word.includes('/')
    if(match.index<offset||(shell&&!path))continue
    const color=path?blue:/^(warn|警告)/i.test(word)?yellow:/^(success|succeeded|done|ok|成功)/i.test(word)?green:red
    paint(match.index,match.index+word.length,color)
    if(spans.length>=6)break
  }
  return spans
}

export function installTerminalColors(t:Terminal){
  const rows=new Map<IMarker,Span[]>()
  function clear(){
    for(const marker of rows.keys())marker.dispose()
    rows.clear()
  }
  const buffers=t.buffer.onBufferChange(clear)
  const render=t.onRender(({start,end})=>{
    const b=t.buffer.active
    if(b.type!=='normal')return
    const previous=new Map<number,IMarker>()
    for(const marker of rows.keys()){
      const y=marker.line-b.viewportY
      if(marker.isDisposed||y<0||y>=t.rows||previous.has(y)){
        marker.dispose()
        rows.delete(marker)
      }else previous.set(y,marker)
    }
    const cell=b.getNullCell()
    for(let y=start;y<=end;y++){
      const line=b.getLine(b.viewportY+y)
      const next=line?highlights(line,t.cols,cell):[]
      const old=previous.get(y)
      if(old){
        // Adding a decoration schedules a full redraw. Reuse unchanged markers.
        const prior=rows.get(old)!
        if(prior.length===next.length&&prior.every((s,i)=>s.x===next[i].x&&s.width===next[i].width&&s.foregroundColor===next[i].foregroundColor))continue
        old.dispose()
        rows.delete(old)
      }
      if(!next.length)continue
      const marker=t.registerMarker(b.viewportY+y-b.baseY-b.cursorY)
      rows.set(marker,next)
      for(const span of next)t.registerDecoration({marker,...span,layer:'bottom'})
    }
  })
  return {dispose(){render.dispose();buffers.dispose();clear()}}
}
