"use strict";
const $ = id => document.getElementById(id);
const tokenStorageKey = "tts-reader-token";
const queryToken = new URLSearchParams(location.search).get("token") || "";
if (queryToken) {
  try { sessionStorage.setItem(tokenStorageKey, queryToken); } catch {}
  history.replaceState({}, document.title, "/");
}
let storedToken = "";
try { storedToken = sessionStorage.getItem(tokenStorageKey) || ""; } catch {}
const apiToken = queryToken || storedToken;
const base = "/api/v1/playback";
const encoder = new TextEncoder();
const decoder = new TextDecoder();
const panel = $("panel");
const pages = {all:"My library",favorites:"Favorites",marks:"Bookmarks"};
const defaults = {theme:"light",voice:"",rate:0,volume:100,chunk:250,sort:"recent",rows:false,size:24,
  paper:"paper",face:"serif",leading:"1.7",measure:"700",finished:[],favorites:[],marks:[],recent:[],selected:""};
let prefs = {...defaults};
let books = [], selected, data, chapters = [], page = "all", state = "stopped", busy = false;
let connected = false, source, dragging = false, spoken = 0, preview = null, filter = "all", ready = false;
let pageStart = 0, following = true, timerEnd = 0, noticeTimeout, lastVolume = 90;
let pendingWrite = Promise.resolve();
const rates = {"-4":"Slowest","-2":"Slower","0":"Normal","2":"Faster","4":"Fastest"};
const problems = {
  api_token_required:"Session expired. Reopen Folio or use the link from the running server.",
  book_modified:"The text has changed. Import the new version to continue.",
  progress_in_use:"This book is playing in another session. Stop it there first.",
  progress_book_mismatch:"The saved place belongs to a different text. It has not been changed.",
  progress_format_unsupported:"The saved data could not be read. It has not been changed.",
  book_not_utf8:"Choose non-empty plain text saved as UTF-8.",
  internal_error:"Could not complete this action. Check your Windows voice and local storage."
};
function icon(id) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
  svg.setAttribute("aria-hidden","true");
  const use = document.createElementNS(svg.namespaceURI,"use");
  use.setAttribute("href","/assets/icons.svg#"+id);
  svg.append(use);
  return svg;
}
document.querySelectorAll("[data-i]").forEach(i=>i.replaceWith(icon(i.dataset.i)));
function buttonLabel(id,title) {
  $(id).title=title;
  $(id).setAttribute("aria-label",title);
}
document.querySelectorAll("button[title]").forEach(b=>buttonLabel(b.id,b.title));
function element(tag,cls,text) {
  const el=document.createElement(tag);
  el.className=cls;
  el.textContent=text||"";
  return el;
}
function notice(message,persist=false) {
  clearTimeout(noticeTimeout);
  $("toast").textContent=message;
  $("toast").hidden=false;
  if(!persist) noticeTimeout=setTimeout(()=>$("toast").hidden=true,4000);
}
function report(err) {
  const message = err instanceof TypeError ? "Could not connect to the local reader. Reopen the app." : err.message;
  if(panel.open) $("error").textContent=message;
  else notice(message,true);
}
async function api(path,method="GET",payload) {
  const headers={"X-TTS-Token":apiToken};
  const raw=payload instanceof Blob;
  if (!raw && payload!==undefined) headers["Content-Type"]="application/json";
  const res=await fetch(path,{method,headers,body:raw?payload:JSON.stringify(payload),cache:"no-store",redirect:"error"});
  if(res.status===204)return;
  const result=await res.json();
  if(!res.ok) throw Error(problems[result.code] || result.error || "The reader is unavailable.");
  return result;
}
function persist() {
  if(!ready)return;
  const snapshot=structuredClone(prefs);
  pendingWrite=pendingWrite.then(()=>api("/library/preferences","PUT",snapshot)).catch(report);
  return pendingWrite;
}
async function command(fn) {
  if(busy || !ready) return;
  busy=true;
  $("error").textContent="";
  $("toast").hidden=true;
  render();
  try { await fn(); }
  catch(e) {report(e);}
  finally { busy=false;render(); }
}
const active=()=>state==="playing"||state==="paused"||state==="stopping";
const pos=()=>spoken||selected?.position||0;
const completed=b=>prefs.finished.includes(b.key)&&!b.position;
const inFilter=b=>filter==="all"||(filter==="finished"?completed(b):b.position>0&&!completed(b));
function landscape(el,b) {
  const index=b.cover<0?parseInt(b.key.slice(0,2),16)%6:b.cover;
  el.style.setProperty("--sx",(index%2)*100+"%");
  el.style.setProperty("--sy",Math.floor(index/2)*50+"%");
  el.style.setProperty("--shade",["#102733","#312637","#302026","#191d35","#11322d","#132b43"][index]);
}
function feature(b) {
  $("name").textContent=$("name").title=b.title;
  $("author").textContent=b.author||"My text";
  cover($("big"),b);
  landscape($("scene"),b);
}
function spotlight(b) {
  preview=b===selected?null:b;
  feature(b);
  render();
  window.scrollTo({top:0,behavior:"instant"});
}
function updateCard(button,b) {
  const badge=button.querySelector(".playing");
  badge.hidden=b!==selected||!active();
  const progress=button.querySelector("progress");
  progress.max=b.size;
  progress.value=completed(b)?b.size:b.position;
  progress.hidden=progress.value===0;
  progress.setAttribute("aria-label",completed(b)?"Finished":percent(b)+"% read");
  button.classList.toggle("complete",completed(b));
}
function percent(book) {return Math.min(100,Math.floor(100*book.position/book.size));}
function clock(seconds) {
  const n=Math.max(0,Math.round(seconds));
  const two=v=>String(v).padStart(2,"0");
  return (n>=3600?Math.floor(n/3600)+":"+two(Math.floor(n/60)%60):Math.floor(n/60))+":"+two(n%60);
}
function paintRange(el) {
  el.style.setProperty("--fill",(100*el.value/el.max)+"%");
}
function cover(el,b) {
  el.classList.toggle("classic",b.cover>=0);
  el.classList.toggle("personal",b.cover<0);
  el.replaceChildren();
  if(b.cover<0) {
    el.append(element("span","imprint",b.title.slice(0,65)));
    el.dataset.edition=String(parseInt(b.key.slice(2,4),16)%3);
  }
  el.style.setProperty("--binding",["#903851","#294b49","#3c355d","#435f80","#813b24"][parseInt(b.key.slice(0,2),16)%5]);
  el.style.setProperty("--x",b.cover%3*50+"%");
  el.style.setProperty("--y",Math.floor(b.cover/3)*100+"%");
}
function bookButton(b,mark) {
  const button=element("button","book");
  button.dataset.key=b.key;
  const art=element("span","cover");
  cover(art,b);
  const meta=element("span","meta");
  meta.append(element("b","",b.title),element("small","",mark?mark.label:b.author||"My text"));
  button.append(art,meta);
  button.title=b.title+(mark?" · "+mark.label:"");
  if(!mark && prefs.favorites.includes(b.key)){
    const pin=element("span","pin liked");
    pin.append(icon("heart"));
    button.append(pin);
  }
  if(!mark) {
    const badge=element("span","playing");
    badge.append(icon("audio-lines"));
    button.append(badge,element("progress",""));
    updateCard(button,b);
  }
  button.onclick=()=>command(async()=>{
    if(!mark && (active()||selected===b)) {spotlight(b);return;}
    if(selected!==b) await openBook(b);
    else spotlight(b);
    if(mark) await seek(mark.byte,false,true);
    showReader(false);
    window.scrollTo({top:0,behavior:"instant"});
    if(mark)$("play").focus({preventScroll:true});
  });
  return button;
}
function shelf() {
  const focus=$("books").contains(document.activeElement)?document.activeElement.dataset.key:null;
  $("filters").hidden=page==="marks";
  $("heading").textContent=pages[page];
  $("grid").setAttribute("aria-pressed",!prefs.rows);
  $("list").setAttribute("aria-pressed",prefs.rows);
  $("books").classList.toggle("rows",prefs.rows||page==="marks");
  document.querySelector(".arrange").hidden=page==="marks";
  document.querySelectorAll("nav button").forEach(el=>{
    if(page===el.dataset.page)el.setAttribute("aria-current","page");else el.removeAttribute("aria-current");
  });
  const query=$("search").value.trim().toLowerCase();
  const matches=b=>[b.title,b.author].join(" ").toLowerCase().includes(query);
  let items=[];
  if(page==="marks"){
    for(const mark of prefs.marks){
      const b=books.find(v=>v.key===mark.key);
      if(!b||!matches(b))continue;
      const row=element("div","record");
      const remove=element("button","");
      remove.title="Remove bookmark";remove.setAttribute("aria-label","Remove bookmark from "+b.title);
      remove.append(icon("trash-2"));
      remove.onclick=()=>{prefs.marks=prefs.marks.filter(v=>v!==mark);persist();shelf();render();};
      row.append(bookButton(b,mark),remove);items.push(row);
    }
  }else{
    const visible=books.filter(b=>inFilter(b)&&matches(b)&&(page==="all"||prefs.favorites.includes(b.key)));
    const rank=b=>prefs.recent.includes(b.key)?prefs.recent.indexOf(b.key):Infinity;
    if(prefs.sort==="recent") visible.sort((a,b)=>b.added-a.added);
    if(prefs.sort==="last") visible.sort((a,b)=>rank(a)-rank(b));
    if(["title","author"].includes(prefs.sort))visible.sort((a,b)=>a[prefs.sort].localeCompare(b[prefs.sort]));
    items=visible.map(b=>bookButton(b));
  }
  $("count").textContent=items.length;
  if(!items.length)items.push(element("p","empty",query?"No matching books":page==="marks"?"No saved bookmarks yet":filter!=="all"?"No books in this view yet":"No favorites yet"));
  $("books").replaceChildren(...items);
  if(focus)items.find(item=>item.dataset.key===focus)?.focus({preventScroll:true});
}
function chapterIndex(at=pos()) {
  return Math.max(0,chapters.findLastIndex(c=>c.byte<=at));
}
function indexText(text) {
  chapters=[];
  const headings=/^(?:(?:chapter|part|розділ|частина)\s+(?:[IVXLCDM]+|\d+)\b.*|#{1,3}\s+.+)$/gimu;
  let previous=0,offset=0;
  for(const m of text.matchAll(headings)){
    offset+=encoder.encode(text.slice(previous,m.index)).length;
    previous=m.index;
    if(!chapters.length && offset>0 && text.slice(0,m.index).trim())chapters.push({byte:0,title:"Opening"});
    const heading=m[0].slice(0,116).replace(/^#+\s*/,"").replace(/^chapter\s+([0-9ivxlcdm]+)\.?\s*/i,(_,n)=>"Chapter "+n+" · ").replace(/ · $/,"");
    chapters.push({byte:offset,title:heading});
    if(chapters.length===1500)break;
  }
  if(!chapters.length) chapters.push({byte:0,title:"Full text"});
  let words=0;
  const pattern=/\S+/gu;
  while(pattern.test(text))words++;
  selected.seconds=Math.max(1,Math.round(Math.max(words,text.length/8)*60/155));
  data=encoder.encode(text);
}
function boundary(byte) {
  let at=Math.max(0,Math.min(data.length-1,Math.floor(byte)));
  while(at>0 && (data[at]&192)===128)at--;
  return at;
}
function wordNear(byte){
  const at=boundary(byte);
  if(!at)return 0;
  for(let i=at-1;i>=Math.max(at-100,0);i--)if(data[i]<=32)return i+1;
  return at;
}
function estimate(){return selected.seconds/Math.pow(1.105,prefs.rate);}
function timebar(byte){
  const total=estimate();
  $("elapsed").textContent=clock(total*byte/selected.size);
  $("duration").textContent="≈ "+clock(total);
  $("seek").value=Math.round(10000*byte/selected.size);
  $("seek").setAttribute("aria-valuetext",Math.round(byte*100/selected.size)+"% of text");
  paintRange($("seek"));
}
function render(){
  const locked=!selected||busy||!connected||state==="stopping";
  for(const id of ["expand","play","toggle","seek","read","mark","fav","chapters","rewind","forward","previous","next","mute","volume","apply","stop","saveBook"])$(id).disabled=locked;
  if(!selected)return;
  const playing=state==="playing", paused=state==="paused", shown=preview||selected;
  const label=playing?"Pause":paused?"Resume":completed(selected)||state==="finished"?"Replay":pos()?"Resume":"Play book";
  const status=busy?"One moment…":!connected?"Reconnecting…":state==="failed"?"Reading interrupted":state==="stopping"?"Stopping…":playing?"Now playing":paused?"Paused":completed(selected)||state==="finished"?"Finished":pos()?"Continue listening":"Ready to play";
  $("mode").textContent=(preview?"Book preview":status)+(shown.position&&!completed(shown)?" · "+percent(shown)+"%":"");
  $("play").replaceChildren(icon(!preview&&playing?"pause":"play"),element("span","",preview?(preview.position?"Resume":"Play book"):label));
  $("read").replaceChildren(icon(preview?"headphones":"book-open"),document.createTextNode(preview?"Current book":"Read along"));
  $("toggle").replaceChildren(icon(playing?"pause":"play"));
  buttonLabel("toggle",label);
  const idx=chapterIndex();
  $("chapter").textContent=chapters[idx].title;
  updateDetail();
  $("next").disabled=locked||idx===chapters.length-1;
  $("previous").disabled=locked||pos()===0;
  $("rewind").disabled=locked||pos()===0;
  $("forward").disabled=locked||pos()===selected.size;
  $("stop").disabled=locked||!active();
  const fav=prefs.favorites.includes(shown.key);
  $("fav").setAttribute("aria-pressed",fav);
  buttonLabel("fav",fav?"Remove from favorites":"Add to favorites");
  const saved=prefs.marks.some(m=>m.key===selected.key&&m.byte===pos());
  $("mark").setAttribute("aria-pressed",saved);
  buttonLabel("mark",saved?"Remove bookmark":"Save bookmark");
  $("rateLabel").textContent=rates[prefs.rate];
  $("volume").value=prefs.volume;
  paintRange($("volume"));
  $("mute").replaceChildren(icon(prefs.volume?"volume-2":"volume-x"));
  buttonLabel("mute",prefs.volume?"Mute":"Unmute");
  if(!dragging)timebar(pos());
  if(!$("reader").hidden)readPage(pos());
}
function updateDetail(){
  if(preview){$("detail").textContent="";return;}
  const left=Math.ceil(estimate()*(1-pos()/selected.size)/60);
  const length=(left>=60?Math.floor(left/60)+"h ":"")+(left%60)+"m";
  $("detail").textContent=completed(selected)||state==="finished"?"":[chapters.length>1?"Ch. "+(chapterIndex()+1)+" of "+chapters.length:"","≈ "+length+(pos()?" left":"")].filter(Boolean).join(" · ");
}
async function openBook(b){
  const opened=await api("/library/open?key="+b.key,"POST");
  if(active() && selected?.id!==opened.id)await stop();
  selected=b;
  b.id=opened.id;
  b.position=opened.position;
  indexText(opened.text);
  const snapshot=await api(base);
  state="stopped"; spoken=0;preview=null;
  if(snapshot.book_id===b.id){state=snapshot.state;b.position=state==="finished"?0:snapshot.current_byte;spoken=snapshot.spoken_byte||0;}
  $("mini").textContent=$("filmTitle").textContent=$("readerTitle").textContent=b.title;
  $("filmAuthor").textContent=b.author||"My text";
  feature(b);
  landscape($("panorama"),b);
  for(const id of ["jacket","small"])cover($(id),b);
  $("passage").replaceChildren();
  following=true;
  prefs.selected=b.key;
  persist();
  shelf();render();
}
async function loadBooks(key) {
  const items=await api("/library/books");
  const fresh=items.map((b,i)=>({...b,cover:b.added?-1:i}));
  const old=books;
  if(active()&&selected){
    books=fresh.map(b=>b.key===selected.key?selected:b);
    spotlight(books.find(b=>b.key===key)||selected);
    shelf();
    return;
  }
  books=fresh;
  try{await openBook(books.find(b=>b.key===key)||books[0]);}catch(e){books=old;throw e;}
}
function onPlayback(s){
  if(!selected || s.book_id!==selected.id)return;
  const before=state, wasVisible=inFilter(selected);
  state=s.state;
  spoken=s.spoken_byte||0;
  selected.position=s.current_byte;
  if(state==="failed"&&before!==state)notice(problems[s.error_code]||"Reading stopped. Check the selected Windows voice.",true);
  if(state==="finished"){
    timerEnd=0;
    selected.position=0;
    spoken=selected.size;
    if(!prefs.finished.includes(selected.key)){prefs.finished.push(selected.key);persist();}
  }else if((state==="playing"||selected.position)&&prefs.finished.includes(selected.key)){
    prefs.finished=prefs.finished.filter(k=>k!==selected.key);persist();
  }
  if(wasVisible!==inFilter(selected)||prefs.sort==="last"&&before!==state)shelf();
  else if(page!=="marks"){
    const card=$("books").querySelector('[data-key="'+selected.key+'"]');
    if(card)updateCard(card,selected);
  }
  render();
}
function wordProgress(s){
  if(!selected || s.book_id!==selected.id || state!=="playing")return;
  const previous=chapterIndex();
  spoken=s.spoken_byte||s.current_byte;
  if(previous!==chapterIndex())render();
  else updateDetail();
  if(!dragging)timebar(pos());
  if(!$("reader").hidden)readPage(pos());
  const saved=prefs.marks.some(m=>m.key===selected.key&&m.byte===pos());
  $("mark").setAttribute("aria-pressed",saved);
  buttonLabel("mark",saved?"Remove bookmark":"Save bookmark");
}
async function stop(){
  onPlayback(await api(base+"/stop","POST"));
}
async function start(){
  const s=await api(base,"POST",{book_id:selected.id,voice:prefs.voice,rate:prefs.rate,volume:prefs.volume,chunk_size:prefs.chunk});
  prefs.recent=[selected.key,...prefs.recent.filter(k=>k!==selected.key)].slice(0,80);
  persist();
  onPlayback(s);
  onPlayback(await api(base));
}
function toggle(){
  command(async()=>{
    if(state==="playing")onPlayback(await api(base+"/pause","POST"));
    else if(state==="paused")onPlayback(await api(base+"/resume","POST"));
    else await start();
  });
}
async function seek(target,replay=state==="playing",exact=false){
  const at=exact?boundary(target):wordNear(target);
  if(active())await stop();
  onPlayback(await api(base+"/position","PUT",{book_id:selected.id,current_byte:at}));
  setFollow(true);
  if(replay)await start();
}
function skip(seconds) {
  command(()=>seek(pos()+seconds*selected.size/estimate()));
}
$("toggle").onclick=toggle;
$("play").onclick=()=>{
  if(!preview)return toggle();
  command(async()=>{await openBook(preview);await start();});
};
$("stop").onclick=()=>command(async()=>{await stop();timerEnd=0;});
$("previous").onclick=()=>command(()=>{
  let idx=chapterIndex();if(chapters[idx].byte===pos()&&idx>0)idx--;
  return seek(chapters[idx].byte,undefined,true);
});
$("next").onclick=()=>command(()=>seek(chapters[chapterIndex()+1].byte,undefined,true));
$("rewind").onclick=()=>skip(-15);
$("forward").onclick=()=>skip(15);
$("seek").oninput=()=>{dragging=true;timebar($("seek").value*selected.size/10000);};
$("seek").onchange=()=>{const at=$("seek").value*selected.size/10000;dragging=false;command(()=>seek(at));};
$("seek").onpointercancel=()=>{dragging=false;render();};
$("fav").onclick=()=>{
  const key=(preview||selected).key;
  prefs.favorites=prefs.favorites.includes(key)?prefs.favorites.filter(k=>k!==key):[key,...prefs.favorites];
  persist();shelf();render();
};
$("mark").onclick=()=>{
  const mark=prefs.marks.find(m=>m.key===selected.key&&m.byte===pos());
  if(mark)prefs.marks=prefs.marks.filter(m=>m!==mark);
  else{
    if(prefs.marks.length>=100){notice("Bookmark limit reached. Remove an old bookmark first.");return;}
    prefs.marks.unshift({key:selected.key,byte:pos(),label:chapters[chapterIndex()].title.slice(0,65)+" · "+percent(selected)+"%"});
  }
  persist();notice(mark?"Bookmark removed":"Bookmark saved");shelf();render();
};
function choosePage(p) {
  page=p;setFilter("all");$("search").value="";showReader(false);shelf();
}
document.querySelectorAll("nav button").forEach(el=>el.onclick=()=>choosePage(el.dataset.page));
$("home").onclick=()=>choosePage("all");
$("jump").onclick=()=>{showReader(false);spotlight(selected);};
function setFilter(next){
  filter=next;
  document.querySelectorAll("[data-filter]").forEach(b=>b.setAttribute("aria-pressed",b.dataset.filter===filter));
}
document.querySelectorAll("[data-filter]").forEach(b=>b.onclick=()=>{setFilter(b.dataset.filter);shelf();});
$("search").oninput=()=>{showReader(false);shelf();};
$("sort").onchange=()=>{prefs.sort=$("sort").value;persist();shelf();};
for(const id of ["grid","list"])$(id).onclick=()=>{prefs.rows=id==="list";persist();shelf();};
function showPanel(id,title) {
  for(const section of ["readingPrefs","add","settings","options","choices","info","deleteCopy"])$(section).hidden=id!==section;
  $("panelTitle").textContent=title;
  $("error").textContent="";
  if(!panel.open)panel.showModal();
  panel.scrollTop=0;
}
$("close").onclick=()=>panel.close();
panel.onclick=e=>{
  if(e.target===panel){const r=panel.getBoundingClientRect();if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)panel.close();}
};
function choices(title,labels,chosen,apply){
  $("choices").replaceChildren(...labels.map((label,i)=>{
    const b=element("button","",label);
    b.setAttribute("aria-pressed",chosen===i);
    if(i===chosen)b.prepend(icon("check"));
    b.onclick=()=>{panel.close();apply(i);};
    return b;
  }));
  showPanel("choices",title);
  $("choices").children[chosen]?.scrollIntoView({block:"nearest"});
}
$("chapters").onclick=()=>{
  if(selected)choices("Chapters",chapters.map(c=>c.title),chapterIndex(),i=>command(()=>seek(chapters[i].byte,undefined,true)));
};
$("sleep").onclick=$("sleepSetting").onclick=()=>{
  const times=[0,5,10,15,30,45,60];
  choices("Sleep timer",times.map(n=>n?n+" minutes":"Off"),timerEnd?-1:0,i=>{
    timerEnd=i?Date.now()+times[i]*60000:0;
    updateTimer();
    notice(i?"Reading will stop in "+times[i]+" minutes.":"Sleep timer off");
  });
};
function updateTimer(){
  if(timerEnd && Date.now()>=timerEnd && !busy){
    timerEnd=0;
    if(active())command(async()=>{await stop();notice("Sleep timer ended");});
  }
  $("timer").textContent=timerEnd?clock((timerEnd-Date.now())/1000):"";
}
setInterval(updateTimer,1000);
const dark=matchMedia("(prefers-color-scheme: dark)");
function theme(){
  document.documentElement.classList.toggle("dark",prefs.theme==="dark"||prefs.theme==="system"&&dark.matches);
}
dark.onchange=theme;
$("theme").onchange=()=>{prefs.theme=$("theme").value;theme();persist();};
$("prefs").onclick=()=>{
  $("remove").hidden=!selected?.added;
  showPanel("settings","Settings");
};
$("remove").onclick=()=>{
  $("confirmation").textContent="Remove “"+selected.title+"” from your library?";
  showPanel("deleteCopy","Remove book");
};
$("confirm").onclick=()=>command(async()=>{
  const key=selected.key;
  if(active())await stop();
  await api("/library/book?key="+key,"DELETE");
  prefs.marks=prefs.marks.filter(m=>m.key!==key);
  prefs.favorites=prefs.favorites.filter(k=>k!==key);
  prefs.recent=prefs.recent.filter(k=>k!==key);
  prefs.finished=prefs.finished.filter(k=>k!==key);
  await loadBooks();
  panel.close();choosePage("all");notice("Library copy removed");
});
$("about").onclick=async()=>{
  showPanel("info","About");
  try{$("licenses").textContent=await (await fetch("/assets/licenses.txt")).text();}catch(e){report(e);}
};
$("voiceButton").onclick=$("speaking").onclick=()=>{
  $("voice").value=prefs.voice;
  $("rate").value=prefs.rate;
  $("vol").value=prefs.volume;
  $("chunk").value=prefs.chunk;
  paintRange($("vol"));
  showPanel("options","Voice & playback");
};
async function adjust(opts) {
  if(volumeUpdate)await volumeUpdate;
  const restart=["chunk","rate","voice"].some(k=>Object.hasOwn(opts,k)&&opts[k]!==prefs[k]);
  const playing=state==="playing"&&restart;
  if(restart&&active())await stop();
  else if(active()&&opts.volume!==prefs.volume)await api("/library/volume","PUT",{volume:opts.volume});
  Object.assign(prefs,opts);
  persist();panel.close();
  if(playing)await start();
}
$("apply").onclick=()=>command(()=>adjust({voice:$("voice").value||"",rate:+$("rate").value,volume:+$("vol").value,chunk:+$("chunk").value}));
$("vol").oninput=()=>paintRange($("vol"));
let volumeUpdate=null, pendingVolume=null;
async function applyVolume(){
  while(pendingVolume!==null){
    const {volume,id}=pendingVolume;
    pendingVolume=null;
    if(!active()||id!==selected.id)continue;
    try{await api("/library/volume","PUT",{volume});}
    catch(err){if(active()&&selected.id===id)report(err);}
  }
  volumeUpdate=null;
}
$("volume").oninput=()=>{
  prefs.volume=+$("volume").value;
  paintRange($("volume"));
  $("mute").replaceChildren(icon(prefs.volume?"volume-2":"volume-x"));
  buttonLabel("mute",prefs.volume?"Mute":"Unmute");
  if(active()){
    pendingVolume={volume:prefs.volume,id:selected.id};
    volumeUpdate??=applyVolume();
  }
};
$("volume").onchange=persist;
$("mute").onclick=()=>command(()=>{
  if(prefs.volume)lastVolume=prefs.volume;
  return adjust({volume:prefs.volume?0:lastVolume});
});
async function loadVoices(){
  const response=await api("/api/v1/voices");
  for(const item of response.voices){
    const voice=item.name;
    const option=document.createElement("option");
    option.value=voice;option.textContent = voice;
    $("voice").append(option);
  }
  if(prefs.voice&&!response.voices.some(v=>v.name===prefs.voice))prefs.voice="";
  $("voice").value=prefs.voice;
}
let pendingFile;
function inputMode(file) {
  $("fileTab").setAttribute("aria-pressed",file);
  $("textTab").setAttribute("aria-pressed",!file);
  $("drop").hidden=!file;$("text").hidden=file;
  $("title").value=file&&pendingFile?pendingFile.name.replace(/\.(txt|md)$/i,""):"";
}
function selectFile(file){
  pendingFile=file;
  $("fileName").textContent=file?.name||"Choose or drop a text file";
  inputMode(true);
}
$("fileTab").onclick=()=>inputMode(true);
$("textTab").onclick=()=>{inputMode(false);$("text").focus();};
$("file").onchange=()=>selectFile($("file").files[0]);
$("upload").onclick=()=>{
  $("add").reset();selectFile(null);
  showPanel("add","Add book");
};
window.ondragover=e=>{
  e.preventDefault();
  if(!panel.open&&e.dataTransfer.types.includes("Files"))$("dropScreen").hidden=false;
};
window.ondragleave=e=>{if(!e.relatedTarget)$("dropScreen").hidden=true;};
window.ondrop=e=>{
  e.preventDefault();$("dropScreen").hidden=true;
  const file=e.dataTransfer.files[0];
  if(file){$("upload").click();selectFile(file);}
};
$("add").onsubmit=e=>{
  e.preventDefault();
  command(async()=>{
    const file=$("text").hidden?pendingFile:new Blob([$("text").value]);
    if(!file)throw Error("Choose a text file first.");
    if(file.size>16*1024*1024)throw Error("Choose a file up to 16 MB.");
    const item=await api("/library/import?title="+encodeURIComponent($("title").value.trim()),"POST",file);
    await loadBooks(item.key);
    panel.close();choosePage("all");window.scrollTo(0,0);notice("Added to library");
  });
};
const scrollText=$("scrollText");
const splitSentences=new Intl.Segmenter(undefined,{granularity:"sentence"});
let lines=[],lit=null,nextStart=0;
function applyPaper(){
  $("reader").dataset.paper=prefs.paper;
  $("passage").style.setProperty("--size",prefs.size+"px");
  $("passage").style.setProperty("--leading",prefs.leading);
  $("passage").style.setProperty("--measure",prefs.measure+"px");
  $("passage").style.fontFamily=({serif:"var(--big)",sans:"var(--font)",classic:"Georgia,serif"})[prefs.face];
  for(const id of ["face","measure","leading"])$(id).value=prefs[id];
  document.querySelectorAll("[data-paper]").forEach(b=>b.setAttribute("aria-pressed",prefs.paper===b.dataset.paper));
  $("smaller").disabled=prefs.size<=16;
  $("larger").disabled=prefs.size>=36;
}
function setFollow(yes){
  following=yes;
  $("follow").setAttribute("aria-pressed",yes);
  $("follow").replaceChildren(icon("audio-lines"),document.createTextNode(yes?"Following":"Back to voice"));
}
function showReader(show){
  if(!$("cinema").hidden)showCinema(false);
  document.body.classList.toggle("reading",show);
  $("reader").hidden=!show;
  $("spotlight").hidden=$("shelf").hidden=show;
  if(show){
    setFollow(true);
    applyPaper();
    readPage(pos(),true);
    scrollText.focus({preventScroll:true});
  }
}
function fillPage(start,end){
  pageStart=start;
  nextStart=end??(start+7200>=data.length?data.length:wordNear(start+7200));
  const text=decoder.decode(data.subarray(start,nextStart));
  let at=start;
  const fragment=document.createDocumentFragment();
  lit=null;
  lines=[];
  for(const {segment} of splitSentences.segment(text)){
    const from=at;
    at+=encoder.encode(segment).length;
    const span=element("span","",segment);
    if(segment.trim()){
      const word=from+encoder.encode(segment.slice(0,segment.length-segment.trimStart().length)).length;
      span.title="Play from this sentence";
      span.setAttribute("role","button");
      span.tabIndex=0;
      span.onclick=()=>command(async()=>{setFollow(true);await seek(word,true,true);});
      span.onkeydown=e=>{if(e.key==="Enter"||e.code==="Space"){e.preventDefault();e.stopPropagation();span.click();}};
      lines.push({start:from,end:at,span});
    }
    fragment.append(span);
  }
  $("passage").replaceChildren(fragment);
  $("nextPage").disabled=nextStart>=data.length;
  $("prevPage").disabled=pageStart===0;
}
function readPage(byte,force=false){
  if(!following)return;
  const at=Math.min(byte,data.length-1);
  if(force || !$("passage").childNodes.length || at<pageStart || at>=nextStart || nextStart<data.length&&nextStart-at<900){
    fillPage(wordNear(Math.max(0,at-2100)));
    force=true;
  }
  const hit=lines.find(l=>at<l.end);
  if(!hit||hit===lit&&!force)return;
  lit?.span.classList.remove("active");
  lit=hit;
  hit.span.classList.add("active");
  const rect=scrollText.getBoundingClientRect();
  const top=hit.span.getBoundingClientRect().top-rect.top;
  if(force||top>rect.height*.54||top<rect.height*.12)
    scrollText.scrollTo({top:scrollText.scrollTop+top-rect.height*.29,behavior:force||matchMedia("(prefers-reduced-motion: reduce)").matches?"instant":"smooth"});
}
function browse(){
  if(following){
    scrollText.scrollTo({top:scrollText.scrollTop,behavior:"instant"});
    setFollow(false);
  }
}
scrollText.addEventListener("wheel",browse,{passive:true});
scrollText.addEventListener("touchmove",browse,{passive:true});
scrollText.addEventListener("pointerdown",e=>{if(e.target===scrollText)browse();});
scrollText.addEventListener("keydown",e=>{if(["PageUp","PageDown","ArrowDown","ArrowUp","Home","End","Tab"].includes(e.key))browse();});
$("read").onclick=()=>preview?spotlight(selected):showReader(true);
$("back").onclick=()=>{showReader(false);$("read").focus({preventScroll:true});};
$("follow").onclick=()=>{setFollow(true);readPage(pos(),true);};
$("prevPage").onclick=()=>{browse();fillPage(wordNear(Math.max(0,pageStart-7200)),pageStart);scrollText.scrollTop=scrollText.scrollHeight;};
$("nextPage").onclick=()=>{browse();fillPage(nextStart);scrollText.scrollTop=0;};
$("typeStyle").onclick=()=>showPanel("readingPrefs","Reading appearance");
for(const id of ["larger","smaller"])$(id).onclick=()=>{
  prefs.size=Math.min(36,Math.max(16,prefs.size+(id==="larger"?2:-2)));
  applyPaper();persist();readPage(pos(),true);
};
for(const id of ["face","leading","measure"])$(id).onchange=()=>{
  prefs[id]=$(id).value;applyPaper();persist();readPage(pos(),true);
};
document.querySelectorAll("[data-paper]").forEach(b=>b.onclick=()=>{
  prefs.paper=b.dataset.paper;applyPaper();persist();
});
let windowTransition=Promise.resolve();
function showCinema(on){
  if(on){
    if(!$("reader").hidden)showReader(false);
    spotlight(selected);
  }
  $("cinema").hidden=!on;
  $("spotlight").hidden=$("shelf").hidden=on;
  document.body.classList.toggle("watching",on);
  $("expand").replaceChildren(icon(on?"shrink":"expand"));
  buttonLabel("expand",on?"Exit full screen":"Full-screen player");
  if(window.chrome?.webview){
    windowTransition=windowTransition.then(()=>api("/library/fullscreen","PUT",{enabled:on})).catch(report);
  }else if(on&&document.fullscreenEnabled){
    document.documentElement.requestFullscreen().catch(()=>{});
  }else if(!on&&document.fullscreenElement)document.exitFullscreen().catch(()=>{});
  $(on?"exitCinema":"expand").focus({preventScroll:true});
}
document.onfullscreenchange=()=>{if(!document.fullscreenElement&&!$("cinema").hidden)showCinema(false);};
$("expand").onclick=()=>showCinema($("cinema").hidden);
$("exitCinema").onclick=()=>showCinema(false);
$("cinemaRead").onclick=()=>showReader(true);
window.onkeydown=e=>{
  if(!panel.open&&e.key==="Escape"){if(!$("cinema").hidden)showCinema(false);else if(!$("reader").hidden)$("back").click();return;}
  if(panel.open||e.ctrlKey||e.altKey||e.metaKey||e.target.closest("button,input,select,textarea"))return;
  const control=({Space:"toggle",ArrowLeft:"rewind",ArrowRight:"forward",KeyB:"mark"})[e.code];
  if(control){e.preventDefault();if(!e.repeat)$(control).click();}
};
function subscribe(){
  source=new EventSource("/api/v1/events?token="+encodeURIComponent(apiToken));
  source.onerror=()=>{connected=false;render();};
  let seq=0;
  for(const name of ["playback.snapshot","playback.started","chunk.started","speech.progress","progress.updated","playback.paused","playback.resumed","playback.stopping","playback.stopped","playback.finished","playback.failed","position.updated"]){
    source.addEventListener(name,e=>{
      const event=JSON.parse(e.data);
      if(event.seq<=seq)return;
      seq=event.seq;
      connected=true;
      if(name==="speech.progress")wordProgress(event.playback);else onPlayback(event.playback);
      if(event.type==="playback.snapshot")render();
    });
  }
}
async function init(){
  $("upload").disabled=true;
  if(!apiToken)throw Error(problems.api_token_required);
  let saved={};
  try{saved=await api("/library/preferences");}
  catch(e){notice("Could not restore preferences. Using defaults.");}
  prefs={...defaults,...saved};
  for(const key of ["recent","favorites","marks","finished"])if(!Array.isArray(prefs[key]))prefs[key]=[];
  prefs.marks=prefs.marks.filter(m=>m&&typeof m.key==="string"&&Number.isSafeInteger(m.byte)&&m.byte>=0);
  for(const id of ["face","leading","measure"])if(![...$(id).options].some(o=>o.value===prefs[id]))prefs[id]=defaults[id];
  if(!["paper","ivory","night","midnight"].includes(prefs.paper))prefs.paper=defaults.paper;
  if(!Number.isInteger(prefs.size)||prefs.size<16||prefs.size>36)prefs.size=24;
  if(![120,250,400].includes(prefs.chunk))prefs.chunk=250;
  if(!Object.hasOwn(rates,prefs.rate))prefs.rate=0;
  if(!Number.isInteger(prefs.volume)||prefs.volume<0||prefs.volume>100)prefs.volume=100;
  $("theme").value=prefs.theme;
  $("sort").value=prefs.sort;
  theme();
  try{await loadBooks(prefs.selected);}catch(e){
    const items=await api("/library/books");
    const fallback=items.find(b=>b.key!==prefs.selected);
    if(!fallback)throw e;
    await loadBooks(fallback.key);
    notice("Could not restore the last book. Your saved place was left unchanged.");
  }
  ready=true;
  $("upload").disabled=false;
  subscribe();
  loadVoices().catch(()=>notice("Voice list unavailable. Using the Windows default."));
}
init().catch(e=>{$("mode").textContent="Library unavailable";report(e);});
