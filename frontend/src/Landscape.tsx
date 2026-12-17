import { useLayoutEffect, useRef } from 'react'

// Hand-composed night landscape. Draw once at double resolution for high DPI displays.
type Point=[number,number]
function paint(g:CanvasRenderingContext2D) {
  let seed=427
  const rand=()=>{ seed=(Math.imul(1664525,seed)+1013904223)>>>0;return seed/4294967296 }
  const width=1150,height=336
  const gradient=(x:number,y:number,x2:number,y2:number,colors:string[])=>{
    const grad=g.createLinearGradient(x,y,x2,y2)
    colors.forEach((c,i)=>grad.addColorStop(i/(colors.length-1),c))
    return grad
  }
  const dot=(x:number,y:number,r:number,c:string)=>{
    g.fillStyle=c;g.beginPath();g.arc(x,y,r,0,Math.PI*2);g.fill()
  }
  const line=(x:number,y:number,x2:number,y2:number,c:string,w:number)=>{
    g.strokeStyle=c;g.lineWidth=w;g.beginPath();g.moveTo(x,y);g.lineTo(x2,y2);g.stroke()
  }
  const fill=(points:Point[],c:string|CanvasGradient)=>{
    g.beginPath()
    for(const [x,y] of points)g.lineTo(x,y)
    g.closePath();g.fillStyle=c;g.fill()
  }
  const glow=(x:number,y:number,r:number,colors:string[])=>{
    const grad=g.createRadialGradient(x,y,0,x,y,r)
    colors.forEach((c,i)=>grad.addColorStop(i/(colors.length-1),c))
    g.fillStyle=grad;g.fillRect(x-r,y-r,r*2,r*2)
  }
  g.setTransform(2,0,0,2,0,0)
  g.fillStyle=gradient(0,0,0,210,['#122338','#1b5263','#459292','#91cca9','#456e70'])
  g.fillRect(0,0,width,height)
  glow(834,104,335,['#c9ecc769','#80e8ca18','#43bec000'])
  glow(838,74,120,['#fff4c8aa','#ccffdb23','#cff3dc00'])
  for(let i=0;i<300;i++){
    const x=rand()*1150,y=rand()*118
    dot(x,y,rand()**4*1.05+.2,'rgba(215,255,253,'+(rand()*.76+.14)+')')
  }
  for(const [x,y] of [[455,58],[598,21],[1030,41],[727,51],[272,70]]){
    glow(x,y,7,['#bffdf899','#d6f5ff00'])
    line(x-2.5,y,x+2.5,y,'#edfef4',.7);line(x,y-3,x,y+3,'#d7fffb',.65)
  }
  dot(838,74,24,'#fff9d6')
  for(let i=0;i<88;i++){
    const x=rand()*1150,y=rand()*85+61,w=14+rand()*160
    fill([[x,y],[x+w*.64,y-2-rand()*3],[x+w,y-2.1],[x+w*.4,y+1]],i%2?'#c5ffee14':'#e5ffd915')
  }
  // Subdivide ridges to give each pass its own rock and treeline silhouettes.
  function fractured(a:Point,b:Point,noise:number,pts:Point[]){
    if(b[0]-a[0]<1.7){pts.push(a);return}
    const mid:Point=[(a[0]+b[0])/2,(a[1]+b[1])/2+(rand()-.5)*noise]
    fractured(a,mid,noise*.63,pts);fractured(mid,b,noise*.63,pts)
  }
  function tree(x:number,y:number,h:number,c:string){
    const t:Point[]=[[x,y-h]]
    for(const dir of [1,-1]){
      for(let i=0;i<13;i++){
        const v=dir===1?(i+1)/14:1-i/14
        const w=dir*h*(.024+v*.15)*(.48+rand()*.52)
        t.push([x+w,y-h*(1-v)],[x+w*.42,y-h*(1-v+.033)])
      }
      if(dir===1)t.push([x+h*.034,y+2],[x-h*.034,y+2])
    }
    fill(t,c)
  }
  function ridge(corners:Point[],c:string,c2:string,noise:number,pines=0){
    const pts:Point[]=[]
    for(let i=1;i<corners.length;i++)fractured(corners[i-1],corners[i],noise,pts)
    const first=corners[0],last=corners[corners.length-1]
    fill([...pts,last,[last[0],height],[first[0],height]],gradient(0,80,0,254,[c,c2]))
    if(pines)for(const [x,y] of pts){
      if(rand()<.45)tree(x,y+3,3+rand()**3*pines,c)
    }
  }
  ridge([[0,102],[360,93],[434,68],[460,82],[483,74],[520,97],[588,65],[617,93],[655,106],[701,78],[728,90],[765,113],[792,99],[840,132],[880,97],[911,103],[969,63],[988,76],[1040,47],[1150,110]],'#347476','#aed0ab',13)
  ridge([[0,61],[274,85],[392,126],[480,97],[549,118],[570,109],[600,120],[660,98],[700,113],[762,135],[806,124],[853,146],[945,87],[1016,98],[1150,60]],'#296370','#81bcaa',11)
  ridge([[0,115],[338,85],[390,93],[471,129],[514,120],[539,128],[585,113],[637,137],[720,154],[769,167],[830,153],[935,115],[983,104],[1047,83],[1150,40]],'#1a515e','#478880',10,8)
  ridge([[0,98],[385,170],[491,125],[521,129],[543,142],[581,140],[666,169],[739,201],[820,184],[916,137],[965,133],[1060,90],[1150,87]],'#163b46','#29616a',9,9)
  // Bridge deck, suspension cables and tower lights in perspective.
  const deck=(x:number)=>161-(x-495)*.052
  const metal='#112c37'
  function tower(x:number,h:number,w:number){
    const y=deck(x)
    for(const side of [-1,1]){
      const u=x+side*w
      fill([[u-1.7,y-h],[u+1.6,y-h],[u+3.8,y+84],[u-3.6,y+84]],metal)
      line(u-1,y-h,u-2,y,'#427070',.88)
      dot(u,y-h-1,1.3,'#ffb36b');glow(u,y-h-1,5,['#ff9f4fb3','#ffb55a00'])
    }
    for(const v of [.07,.36,.65,.96,1.32]){
      line(x-w,y-h+h*v,x+w,y-h+h*v,metal,3.1)
    }
  }
  tower(662,59,5)
  tower(948,91,8.5)
  for(const [start,end,h1,h2] of [[466,662,0,59],[662,948,59,91],[948,1150,91,0]]){
    for(const side of [-1,1]){
      g.beginPath()
      for(let x=start;x<=end;x++){
        const r=(x-start)/(end-start)
        const h=(Math.sqrt(h1)*(1-r)-Math.sqrt(h2)*r)**2+Math.sin(Math.PI*r)*8
        const skew=side*((1-r)*h1+r*h2)*.094
        const y=deck(x)-h
        g.lineTo(x+skew,y)
        if((x-start)%8===0) {
          g.save();g.fillStyle='#17343ca8';g.fillRect(x+skew,y,.85,h);g.restore()
        }
      }
      g.strokeStyle='#122e37';g.lineWidth=1.45;g.stroke()
    }
  }
  line(475,deck(475),1150,deck(1150),metal,6)
  line(475,deck(475)-2,1150,deck(1150)-2,'#ab8b61',.86)
  for(let x=484;x<1150;x+=8){
    const y=deck(x)
    dot(x,y-2,.88+rand()*.44,'#ffda89')
    if(x%24===4){
      line(x,y,x,y-7,metal,1)
      glow(x,y-7,5,['#ffbc60bb','#ffb75a00']);dot(x,y-7,1.05,'#ffdc9a')
    }
    line(x,y+2,x+4,y+5,metal,.9);line(x+4,y+5,x+8,y+2,metal,.9)
  }
  line(480,deck(480)+5,1150,deck(1150)+5,metal,1.1)
  ridge([[0,90],[208,115],[387,139],[435,138],[481,150],[547,155],[584,165],[635,183],[716,205],[873,207],[995,157],[1022,134],[1070,125],[1150,85]],'#102b35','#132532',11,18)
  ridge([[0,120],[281,154],[412,152],[514,180],[651,256],[925,229],[995,179],[1050,158],[1150,104]],'#0e1e29','#10151b',12,26)
  for(let i=0;i<68;i++){
    const x=1003+rand()*167
    tree(x,237-(x-1003)*.64,(x-999)*.68*(.2+rand()*.81),'#0e1b25')
  }
  for(let i=0;i<28;i++)tree(350+rand()*136,187+rand()*14,16+rand()*57,'#122733')
  g.fillStyle=gradient(0,0,750,0,['#10151bf9','#111b24ef','#10202bc0','#0e1c2433','#0e151a00'])
  g.fillRect(0,0,width,height)
  g.fillStyle=gradient(0,130,0,314,['#10141a00','#10141a21','#10141ab0','#10141af7','#10141a'])
  g.fillRect(0,130,width,220)
}
export function Landscape(){
  const ref=useRef<HTMLCanvasElement>(null)
  useLayoutEffect(()=>{
    const g=ref.current?.getContext('2d')
    if(g)paint(g)
  },[])
  return <canvas className="landscape" ref={ref} width="2300" height="672" aria-hidden/>
}
