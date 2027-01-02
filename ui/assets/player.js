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
const panel = $("panel");
const pages = {all:"My library",favorites:"Favorites",marks:"Bookmarks"};
const defaults = {theme:"light",voice:"",rate:0,volume:100,chunk:250,sort:"recent",rows:false,size:24,
  paper:"paper",face:"serif",leading:"1.7",measure:"700",finished:[],favorites:[],marks:[],recent:[],selected:"",
  profiles:{},focusLines:"0",recap:false,showSentence:true,pinned:true,wholeBook:false};
let prefs = {...defaults};
let books = [], selected, data, chapters = [], page = "all", state = "stopped", busy = false;
let connected = false, source, dragging = false, spoken = 0, preview = null, filter = "all", ready = false;
let pageStart = 0, following = true, timerEnd = 0, noticeTimeout, lastVolume = 90;
let pendingWrite = Promise.resolve();
// The settings file as last read or written here. A null tag means it has to be
// read again before anything is saved over it.
let syncedPrefs = null, prefsTag = null, repairPrefs = false;
let textMap, returnByte=null, skipBatch=null, dragRange=null, warming=false, compact=false;
let defaultSpeech, voiceNames, sampleRequest, lastSample, measuredSpeed=0;
let activeVoice="",loadingVoices=false;
const bindings=["#80354b","#21554e","#51406d","#284e74","#8c422e"];
function profile(b){
  const p=prefs.profiles[b.key];
  if(!p||typeof p!=="object"||Array.isArray(p))prefs.profiles[b.key]={};
  return prefs.profiles[b.key];
}
const desktop=!!window.chrome?.webview;
const mediaSession=desktop?null:navigator.mediaSession;
const rates = {"-4":"Slowest","-2":"Slower","0":"Normal","2":"Faster","4":"Fastest"};
const problems = {
  api_token_required:"Session expired. Reopen Folio or use the link from the running server.",
  book_modified:"This copy of the text is damaged. Add the book again, or remove it in Settings.",
  progress_in_use:"This book is playing in another session. Stop it there first.",
  progress_book_mismatch:"The saved place belongs to a different text. It has not been changed.",
  progress_format_unsupported:"The saved data could not be read. It has not been changed.",
  progress_damaged:"The saved place is damaged. Reopen the book to continue.",
  voice_silent:"This voice cannot read this text. Choose or install a voice for the language of the book.",
  supertonic_unavailable:"Supertonic 3 could not read this passage. Run scripts/Install-Supertonic.ps1 from Folio and retry.",
  google_auth:"Google Cloud access failed. Check your application default login, billing project and Text-to-Speech API.",
  google_speech:"Google could not read this passage. Check your internet connection and Cloud quota.",
  audio_output:"Check your audio output device, then reopen Folio.",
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
function notice(message,persist=false,action,label="Undo") {
  clearTimeout(noticeTimeout);
  $("toast").textContent=message;
  if(action){
    const button=element("button","",label);
    button.onclick=()=>{$("toast").hidden=true;action();};
    $("toast").append(button);
  }
  $("toast").hidden=false;
  if(!persist) noticeTimeout=setTimeout(()=>$("toast").hidden=true,action?9000:4000);
}
function report(err) {
  const message = err instanceof TypeError ? "Could not connect to the local reader. Reopen the app." : err.message;
  if(panel.open) $("error").textContent=message;
  else notice(message,true);
}
async function api(path,method="GET",payload,signal) {
  const headers={"X-TTS-Token":apiToken};
  const raw=payload instanceof Blob;
  if (!raw && payload!==undefined) headers["Content-Type"]="application/json";
  const res=await fetch(path,{method,headers,body:raw?payload:JSON.stringify(payload),cache:"no-store",redirect:"error",signal});
  if(res.status===204)return;
  if(res.ok && res.headers.get("Content-Type")==="image/jpeg")return res.blob();
  const result=await res.json();
  if(!res.ok) throw Error(problems[result.code] || result.error || "The reader is unavailable.");
  return result;
}
function ownPrefs() {
  const snapshot=structuredClone(prefs);
  // Global defaults come from the pre-upgrade settings. Active choices live
  // in profiles and must never become the next book's defaults.
  Object.assign(snapshot,defaultSpeech);
  delete snapshot.defaultSpeech;
  return snapshot;
}
async function readPrefs() {
  const res=await fetch("/library/preferences",{headers:{"X-TTS-Token":apiToken},cache:"no-store",redirect:"error"});
  if(!res.ok)throw Error("Your bookmarks and settings could not be read.");
  const value=await res.json();
  return {value,tag:res.headers.get("ETag")||"",recovered:res.headers.get("X-Folio-Recovered")};
}
// Returns false when the file on disk is not the version this window has seen.
async function writePrefs(value) {
  const headers={"X-TTS-Token":apiToken,"Content-Type":"application/json"};
  if(prefsTag)headers["If-Match"]=prefsTag;
  const res=await fetch("/library/preferences",{method:"PUT",headers,body:JSON.stringify(value),cache:"no-store",redirect:"error"});
  if(res.status===412)return false;
  if(!res.ok)throw Error("Your latest changes could not be saved. Folio will try again with the next change.");
  prefsTag=res.headers.get("ETag");
  return true;
}
async function savePrefs(action) {
  for(let attempt=0;attempt<5;attempt++){
    if(prefsTag===null)await adoptPrefs();
    const next=ownPrefs();
    const result=action&&changeBookmark(next.marks,action);
    if(result?.error)return result;
    if(result)next.marks=result.marks;
    else if(!repairPrefs&&equalValues(next,syncedPrefs))return;
    if(await writePrefs(next)){
      syncedPrefs=next;repairPrefs=false;
      if(result)prefs.marks=structuredClone(next.marks);
      return result;
    }
    prefsTag=null;
  }
  throw Error("Your latest changes could not be saved. Close other Folio windows and try again.");
}
async function adoptPrefs() {
  const latest=await readPrefs(), theirs=cleanPrefs(latest.value);
  const merged=mergeSettings(syncedPrefs,ownPrefs(),theirs);
  defaultSpeech={voice:merged.voice,rate:merged.rate};
  const speech=()=>{const p=selected&&prefs.profiles[selected.key];return [p?.voice,p?.rate];}, before=speech();
  Object.assign(prefs,merged,{voice:prefs.voice,rate:prefs.rate});
  // Another window chose a new voice or speed for the book that is open here.
  if(!equalValues(before,speech())){useSpeech(profile(selected));measuredSpeed=0;}
  syncedPrefs=structuredClone(theirs);
  for(const b of books){
    const saved=prefs.profiles[b.key];
    if(b.added&&saved)Object.assign(b,bookChanges(b,edition(b,b.cover)));
  }
  prefsTag=latest.tag;
  repairPrefs=!!latest.recovered;
  $("theme").value=prefs.theme;$("sort").value=prefs.sort;
  theme();
  if(selected){displayBook(selected);shelf();render();if(!$("reader").hidden)applyPaper();}
}
function persist() {
  if(!ready)return;
  pendingWrite=pendingWrite.then(()=>savePrefs()).catch(report);
  return pendingWrite;
}
// How the focused control was reached: a click leaves the focus on a button.
let byMouse=false;
window.addEventListener("pointerdown",()=>{byMouse=true;},true);
window.addEventListener("keydown",e=>{if(e.key==="Tab")byMouse=false;},true);
async function command(fn) {
  if(busy || !ready) return;
  const focused=document.activeElement;
  cancelSkip();
  busy=true;
  $("error").textContent="";
  $("toast").hidden=true;
  render();
  try { await fn(); }
  catch(e) {report(e);}
  finally {
    busy=false;render();
    // Controls are disabled meanwhile, which drops the keyboard user's focus.
    if(!byMouse&&document.activeElement===document.body)focused?.focus({preventScroll:true});
  }
}
const active=()=>state==="playing"||state==="paused"||state==="stopping";
const pos=()=>spoken||selected?.position||0;
const completed=b=>b.position===b.size||prefs.finished.includes(b.key)&&!b.position;
const inFilter=b=>filter==="all"||(filter==="finished"?completed(b):b.position>0&&!completed(b));
function landscape(el,b) {
  el.classList.toggle("customScene",b.cover<0);
  if(b.cover<0){
    el.style.setProperty("--shade",bindings[b.palette]);
    el.style.setProperty("--art",b.art?'url("'+b.art+'")':"none");
    return;
  }
  const index=b.cover;
  el.style.setProperty("--sx",(index%2)*100+"%");
  el.style.setProperty("--sy",Math.floor(index/2)*50+"%");
  el.style.setProperty("--shade",["#102733","#312637","#302026","#191d35","#11322d","#132b43"][index]);
}
function feature(b) {
  $("name").textContent=$("name").title=b.title;
  $("name").classList.toggle("long",b.title.length>34);
  $("editBook").hidden=!b.added;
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
  if(b.art){
    const image=element("img","");
    image.src=b.art;image.alt="";
    el.append(image);
  }else if(b.cover<0) {
    el.append(element("span","imprint",b.title),element("span","credit",b.author||"Folio"));
    el.dataset.edition=String(b.design);
    el.style.setProperty("--type",b.title.length>60?"7.5cqw":b.title.length>25?"9cqw":"12cqw");
    el.style.setProperty("--binding",bindings[b.palette]);
  }
  el.style.setProperty("--x",b.cover%3*50+"%");
  el.style.setProperty("--y",Math.floor(b.cover/3)*100+"%");
}
function bookButton(b,mark) {
  const button=element("button","book");
  button.dataset.key=b.key;
  const art=element("span","cover");
  cover(art,b);
  const meta=element("span","meta");
  meta.append(element("b","",mark?.name||b.title),element("small","",mark?(mark.name?b.title+" · ":"")+mark.label:b.author||"My text"));
  if(mark?.note)meta.append(element("small","annotation",mark.note));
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
    if(selected!==b){
      // Keep a copy that cannot be opened on screen, so Settings can remove it.
      try{await openBook(b);}catch(e){showReader(false);spotlight(b);throw e;}
    }else spotlight(b);
    if(mark) await seek(mark.byte,undefined,true);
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
      if(!b||(!matches(b)&&![mark.label,mark.note,mark.name].join(" ").toLowerCase().includes(query)))continue;
      const row=element("div","record");
      const remove=element("button","");
      remove.title="Remove bookmark";remove.setAttribute("aria-label","Remove bookmark from "+b.title);
      remove.append(icon("trash-2"));
      remove.onclick=()=>removeMark(mark);
      const edit=element("button","");
      edit.title="Edit bookmark";edit.setAttribute("aria-label","Edit bookmark in "+b.title);
      edit.append(icon("pencil"));
      edit.onclick=()=>editBookmark(mark);
      row.append(bookButton(b,mark),edit,remove);items.push(row);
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
  let previous=0,offset=0;
  for(const {index,title} of findHeadings(text)){
    offset+=encoder.encode(text.slice(previous,index)).length;
    previous=index;
    if(!chapters.length && offset>0)chapters.push({byte:0,title:"Opening"});
    chapters.push({byte:offset,title});
    if(chapters.length===1500)break;
  }
  if(!chapters.length) chapters.push({byte:0,title:"Full text"});
  data=encoder.encode(text);
  textMap=new TextMap(text,data);
  selected.seconds=Math.max(1,Math.max(textMap.words,text.length/8)*60/155);
  measuredSpeed=0;lastSample=null;
}
function estimate(){return selected.seconds/Math.pow(1.105,prefs.rate);}
function timelineRange(){
  const idx=chapterIndex();
  if(prefs.wholeBook||chapters.length<2)return {start:0,end:selected.size};
  return {start:chapters[idx].byte,end:chapters[idx+1]?.byte??selected.size};
}
function timelineByte(fraction){
  const {start,end}=dragRange||timelineRange();
  return Math.max(start,Math.min(end-1,start+Math.round(fraction*(end-start))));
}
function timebar(byte){
  const {start,end}=dragRange||timelineRange();
  const total=estimate(), from=textMap.fraction(start);
  const chapter=chapters.length>1&&!prefs.wholeBook;
  $("scope").hidden=chapters.length<2;
  $("scope").textContent=chapter?"Chapter":"Book";
  $("scope").setAttribute("aria-label",chapter?"Chapter timeline. Show whole book":"Book timeline. Show current chapter");
  const fraction=Math.max(0,Math.min(1,(byte-start)/(end-start)));
  $("elapsed").textContent=clock(total*(textMap.fraction(byte)-from));
  $("duration").textContent="≈ "+clock(total*(textMap.fraction(end)-from));
  $("seek").value=Math.round(10000*fraction);
  $("seek").setAttribute("aria-valuetext",Math.round(fraction*100)+"% of "+(chapter?"chapter":"book"));
  paintRange($("seek"));
  const idx=chapterIndex(byte), first=chapters[idx].byte, last=chapters[idx+1]?.byte??selected.size;
  const chapterPercent=Math.max(0,Math.min(100,Math.floor(100*(byte-first)/(last-first))));
  $("progressText").textContent=(chapters.length>1?"Ch. "+chapterPercent+"% · ":"")+"Book "+Math.floor(100*byte/selected.size)+"%";
}
function render(){
  const locked=!selected||busy||!connected||state==="stopping";
  for(const id of ["expand","play","toggle","seek","read","mark","fav","chapters","rewind","forward","previous","next","mute","volume","apply","stop","saveBook","return","repeat","prevParagraph","nextParagraph","testVoice","scope","editBook"])$(id).disabled=locked;
  if(!selected)return;
  const playing=state==="playing", paused=state==="paused", shown=preview||selected;
  const label=playing?"Pause":paused?"Resume":completed(selected)||state==="finished"?"Replay":pos()?"Resume":"Play book";
  const status=busy?"One moment…":!connected?"Reconnecting…":state==="failed"?"Reading interrupted":state==="stopping"?"Stopping…":playing?"Now playing":paused?"Paused":completed(selected)||state==="finished"?"Finished":pos()?"Continue listening":"Ready to play";
  $("mode").textContent=(preview?"Book preview":warming&&playing?"Starting voice…":status)+(shown.position&&!completed(shown)?" · "+percent(shown)+"%":"");
  $("toggle").classList.toggle("warming",warming&&playing);
  $("return").hidden=returnByte===null||compact;
  if(mediaSession)mediaSession.playbackState=playing?"playing":paused?"paused":"none";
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
  $("rateLabel").textContent=(active()?activeVoice:prefs.voice).startsWith("chirp:")?"Online":rates[prefs.rate];
  $("volume").value=prefs.volume;
  paintRange($("volume"));
  $("mute").replaceChildren(icon(prefs.volume?"volume-2":"volume-x"));
  buttonLabel("mute",prefs.volume?"Mute":"Unmute");
  if(!dragging)timebar(skipBatch?.target??pos());
  updateMini();
  if(!$("reader").hidden)readPage(pos());
}
function updateDetail(){
  if(preview){$("detail").textContent="";return;}
  const left=Math.ceil(estimate()*(1-textMap.fraction(pos()))/60);
  const length=(left>=60?Math.floor(left/60)+"h ":"")+(left%60)+"m";
  $("detail").textContent=completed(selected)||state==="finished"?"":[chapters.length>1?"Ch. "+(chapterIndex()+1)+" of "+chapters.length:"","≈ "+length+(pos()?" left":"")].filter(Boolean).join(" · ");
}
function displayBook(b){
  $("mini").textContent=$("filmTitle").textContent=$("readerTitle").textContent=b.title;
  $("filmTitle").classList.toggle("long",b.title.length>34);
  $("filmAuthor").textContent=b.author||"My text";
  feature(preview||b);
  landscape($("panorama"),b);
  for(const id of ["jacket","small"])cover($(id),b);
  if(mediaSession && window.MediaMetadata)mediaSession.metadata=new MediaMetadata({title:b.title,artist:b.author||"Folio"});
}
function useSpeech(settings){
  prefs.voice=typeof settings.voice==="string"?settings.voice:defaultSpeech.voice;
  if(voiceNames && !voiceNames.has(prefs.voice))prefs.voice="";
  prefs.rate=Object.hasOwn(rates,settings.rate)?settings.rate:defaultSpeech.rate;
}
async function openBook(b){
  const opened=await api("/library/open?key="+b.key,"POST");
  if(active() && selected?.id!==opened.id)await stop();
  const snapshot=await api(base);
  selected=b;
  const settings=profile(b);
  useSpeech(settings);
  b.id=opened.id;
  b.position=opened.position;
  indexText(opened.text);
  state="stopped"; spoken=0;preview=null;returnByte=null;warming=false;
  dragging=false;dragRange=null;miniLine=null;
  activeVoice="";
  if(snapshot.book_id===b.id){state=snapshot.state;activeVoice=snapshot.voice||"";b.position=state==="finished"?0:snapshot.current_byte;spoken=snapshot.spoken_byte||0;}
  if(opened.recovered)await restorePlace(b,settings.place);
  displayBook(b);
  $("passage").replaceChildren();
  following=true;
  shelf();render();
}
// The server has set a damaged position file aside. Settings remember the place
// about once a minute and at every pause.
async function restorePlace(b,place){
  let known=Number.isSafeInteger(place)&&place>0&&place<=b.size;
  if(known)try{
    b.position=(await api(base+"/position","PUT",{book_id:b.id,current_byte:textMap.position(place)})).current_byte;
  }catch{known=false;}
  notice("The saved place in this book was damaged. "+(known?"Folio returned to the last place it remembers.":"The book opens at the beginning."),true);
}
function edition(b,i){
  if(!b.added)return {...b,cover:i};
  const p=profile(b);
  return {...b,cover:-1,title:typeof p.title==="string"&&p.title?p.title:b.title,author:typeof p.author==="string"?p.author:"",
    design:[0,1,2].includes(p.design)?p.design:parseInt(b.key.slice(2,4),16)%3,
    palette:Number.isInteger(p.palette)&&bindings[p.palette]?p.palette:parseInt(b.key.slice(0,2),16)%bindings.length};
}
async function loadBooks(key) {
  const items=await api("/library/books");
  const fresh=items.map(edition);
  const old=books;
  await Promise.all(fresh.filter(b=>b.hasCover).map(async b=>{
    b.art=old.find(v=>v.key===b.key)?.art;
    if(!b.art){
      try{b.art=URL.createObjectURL(await api("/library/cover?key="+b.key));}
      catch{notice("One of the cover images is unavailable.");}
    }
  }));
  if(active()&&selected){
    books=fresh.map(b=>b.key===selected.key?selected:b);
    spotlight(books.find(b=>b.key===key)||selected);
    shelf();
    return;
  }
  books=fresh;
  try{await openBook(books.find(b=>b.key===key)||books.find(b=>b.key===prefs.recent[0])||books[0]);}catch(e){books=old;throw e;}
}
function rememberListening(force=false){
  const p=profile(selected);
  const changed=prefs.recent[0]!==selected.key;
  if(changed){
    prefs.selected=selected.key;
    prefs.recent=[selected.key,...prefs.recent.filter(k=>k!==selected.key)].slice(0,80);
    if(prefs.sort==="last")shelf();
  }
  if(force||changed||!p.listened||Date.now()-p.listened>60000){
    p.listened=Date.now();p.place=pos();persist();
  }
}
function onPlayback(s){
  if(!selected || s.book_id!==selected.id)return;
  const before=state, wasVisible=inFilter(selected);
  state=s.state;
  activeVoice=s.voice||"";
  if(before!==state)lastSample=null;
  if(state==="playing"&&before!=="playing"&&before!=="paused")warming=true;
  if(state!=="playing"&&state!=="paused")warming=false;
  if(before==="playing"&&state!=="playing"&&prefs.recent[0]===selected.key)rememberListening(true);
  spoken=s.spoken_byte||0;
  selected.position=s.current_byte;
  if(state==="failed"&&before!==state){
    if(/^(voice_|supertonic_|google_|audio_)/.test(s.error_code))notice(problems[s.error_code],true,chooseVoice,"Choose voice");
    else notice(problems[s.error_code]||"Reading stopped. Check the selected voice.",true);
  }
  if(state==="finished"){
    timerEnd=0;
    selected.position=profile(selected).place=0;
    spoken=selected.size;
    if(!prefs.finished.includes(selected.key)){prefs.finished.push(selected.key);persist();}
  }else if((state==="playing"||selected.position&&selected.position<selected.size)&&prefs.finished.includes(selected.key)){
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
  const previous=chapterIndex(), atStart=pos()===0;
  spoken=s.spoken_byte||s.current_byte;
  const now=performance.now();
  if(!lastSample)lastSample={at:pos(),now};
  if(now-lastSample.now>=8000){
    const speed=(textMap.fraction(pos())-textMap.fraction(lastSample.at))*1000/(now-lastSample.now);
    if(speed*estimate()>.4&&speed*estimate()<2.5)measuredSpeed=measuredSpeed ? .6*measuredSpeed+.4*speed : speed;
    lastSample={at:pos(),now};
  }
  rememberListening();
  if(warming||previous!==chapterIndex()||atStart&&pos()>0){warming=false;render();}
  else updateDetail();
  if(!dragging&&!skipBatch)timebar(pos());
  updateMini();
  if(!$("reader").hidden)readPage(pos());
  const saved=prefs.marks.some(m=>m.key===selected.key&&m.byte===pos());
  $("mark").setAttribute("aria-pressed",saved);
  buttonLabel("mark",saved?"Remove bookmark":"Save bookmark");
}
async function stop(){
  onPlayback(await api(base+"/stop","POST"));
}
function checkCloudPermission(voice){
  if(voice.startsWith("chirp:")&&!cloudBooks.has(selected.key)){
    chooseVoice();
    setVoice(voice);
    throw Error("Allow online reading for this book, then apply and press Play.");
  }
}
async function resumeReading(){
  // Another window can change the paused voice independently of our preferences.
  const current=await api(base);
  if(current.book_id!==selected.id||current.state!=="paused")return;
  const voice=current.voice||"";
  checkCloudPermission(voice);
  onPlayback(await api("/library/resume","POST",{book_id:selected.id,voice}));
}
function speechParams(options=prefs){
  checkCloudPermission(options.voice);
  return {book_id:selected.id,voice:options.voice,rate:options.rate,volume:options.volume,chunk_size:options.chunk};
}
async function start(){
  const s=await api(base,"POST",speechParams());
  onPlayback(s);
  onPlayback(await api(base));
}
async function restart(target,play,options=prefs){
  lastSample=null;
  const s=await api("/library/restart","POST",{...speechParams(options),target,play});
  onPlayback(s);
  onPlayback(await api(base));
}
async function listen(){
  if(selected.position===selected.size)return seek(0,true,true,false);
  const last=profile(selected).listened;
  if(prefs.recap&&last&&Date.now()-last>=1800000&&pos()>0&&state!=="finished"){
    await seek(textMap.sentence(pos(),-1),true,true);
  }else if(state==="paused")await resumeReading();
  else await start();
}
function toggle(){
  command(async()=>{
    if(state==="playing")onPlayback(await api(base+"/pause","POST"));
    else await listen();
  });
}
async function seek(target,play=false,exact=false,remember=true){
  const at=exact?textMap.position(target):textMap.word(target);
  const previous=pos();
  // A declined Play request must leave the saved position untouched.
  // start() checks again after the asynchronous position update.
  if(play&&at<selected.size&&!active())checkCloudPermission(prefs.voice);
  if(at===selected.size&&active())await stop();
  if(active())await restart(at,play);
  else{
    onPlayback(await api(base+"/position","PUT",{book_id:selected.id,current_byte:at}));
    if(play&&at<selected.size)await start();
  }
  if(remember&&previous!==at)returnByte=previous;
  Object.assign(profile(selected),{listened:Date.now(),place:at});
  persist();
  setFollow(true);
  if(!$("reader").hidden)readPage(pos(),true);
}
function cancelSkip(){
  if(!skipBatch)return;
  clearTimeout(skipBatch.timer);skipBatch=null;
  $("hint").hidden=true;
}
function skip(seconds) {
  if(!ready||busy||!connected||state==="stopping")return;
  const batch=skipBatch??={origin:pos(),seconds:0};
  clearTimeout(batch.timer);
  batch.seconds+=seconds;
  batch.target=textMap.at(textMap.fraction(batch.origin)+batch.seconds*(measuredSpeed||1/estimate()));
  timebar(batch.target);
  showHint(batch.target);
  $("rewind").disabled=batch.target===0;
  $("forward").disabled=false;
  batch.timer=setTimeout(()=>{
    cancelSkip();
    if(batch.seconds && batch.target!==batch.origin)command(()=>seek(batch.target,false,true));
    else render();
  },300);
}
$("return").onclick=()=>command(async()=>{
  await seek(returnByte,false,true,false);
  returnByte=null;
});
$("toggle").onclick=toggle;
$("play").onclick=()=>{
  if(!preview)return toggle();
  command(async()=>{await openBook(preview);await listen();});
};
$("stop").onclick=()=>command(async()=>{await stop();timerEnd=0;});
$("previous").onclick=()=>command(()=>{
  let idx=chapterIndex();if(chapters[idx].byte===pos()&&idx>0)idx--;
  return seek(chapters[idx].byte,undefined,true);
});
$("next").onclick=()=>command(()=>seek(chapters[chapterIndex()+1].byte,undefined,true));
$("rewind").onclick=()=>skip(-15);
$("forward").onclick=()=>skip(15);
function showHint(at){
  const hint=$("hint");
  hint.textContent=chapters[chapterIndex(at)].title+" · ≈ "+clock(estimate()*textMap.fraction(at))+" — "+textMap.excerpt(at);
  hint.hidden=false;
}
$("scope").onclick=()=>{prefs.wholeBook=!prefs.wholeBook;persist();render();};
$("seek").onpointermove=e=>{
  if(dragging||!selected||skipBatch)return;
  const r=e.target.getBoundingClientRect();
  showHint(timelineByte((e.clientX-r.left)/r.width));
};
$("seek").onpointerleave=()=>{if(!dragging&&!skipBatch)$("hint").hidden=true;};
$("seek").oninput=()=>{
  cancelSkip();dragRange??=timelineRange();dragging=true;
  const at=timelineByte($("seek").value/10000);
  timebar(at);showHint(at);
};
function endDrag(){dragging=false;dragRange=null;$("hint").hidden=true;}
$("seek").onchange=()=>{
  const at=timelineByte($("seek").value/10000);
  endDrag();command(()=>seek(at));
};
$("seek").onpointercancel=()=>{endDrag();render();};
$("fav").onclick=()=>{
  const key=(preview||selected).key;
  prefs.favorites=prefs.favorites.includes(key)?prefs.favorites.filter(k=>k!==key):[key,...prefs.favorites];
  persist();shelf();render();
};
function saveBookmark(action,done){
  pendingWrite=pendingWrite.then(()=>savePrefs(action)).then(result=>{
    if(result.error==="limit")throw Error("Bookmark limit reached. Remove an old bookmark first.");
    if(result.error==="exists")throw Error("A bookmark already exists here. Its notes were kept.");
    if(result.error==="missing"&&action.type!=="edit")throw Error("Another window already removed this bookmark.");
    shelf();render();
    done(result);
  }).catch(report);
  return pendingWrite;
}
function removeMark(mark){
  saveBookmark({type:"remove",mark},({undo})=>{
    notice("Bookmark removed",false,()=>saveBookmark(undo,()=>notice("Bookmark restored")));
  });
}
function editBookmark(mark){
  $("markContext").textContent=mark.label;
  const name=mark.name||"", note=mark.note||"";
  $("markName").value=name;
  $("markNote").value=note;
  const save=$("editMark").querySelector(".primary");
  save.textContent="Save bookmark";
  let restore=false;
  $("editMark").onsubmit=async e=>{
    e.preventDefault();
    const fields={};
    if($("markName").value!==name)fields.name=$("markName").value.trim();
    if($("markNote").value!==note)fields.note=$("markNote").value.trim();
    save.disabled=true;
    await saveBookmark({type:restore?"add":"edit",mark,fields},result=>{
      if(result.error==="missing"){
        restore=true;
        $("error").textContent="Another window removed this bookmark. Copy your draft or restore the bookmark to save it.";
        save.textContent="Restore bookmark";
        return;
      }
      panel.close();
    });
    save.disabled=false;
  };
  showPanel("editMark","Edit bookmark");
  $("markName").focus();
}
$("mark").onclick=()=>{
  const mark=prefs.marks.find(m=>m.key===selected.key&&m.byte===pos());
  if(mark)return removeMark(mark);
  const label=chapters[chapterIndex()].title+" · ≈ "+clock(estimate()*textMap.fraction(pos()))+" — “"+textMap.excerpt(pos(),78)+"”";
  saveBookmark({type:"add",mark:{key:selected.key,byte:pos(),label}},()=>notice("Bookmark saved"));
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
  for(const section of ["readingPrefs","add","settings","options","choices","info","deleteCopy","edit","editMark"])$(section).hidden=id!==section;
  $("panelTitle").textContent=title;
  $("error").textContent="";
  if(!panel.open)panel.showModal();
  panel.scrollTop=0;
}
$("close").onclick=()=>panel.close();
panel.onclose=()=>{sampleRequest?.abort();clearDraft();};
function outsidePanel(e){
  const r=panel.getBoundingClientRect();
  return e.target===panel&&(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom);
}
// Selecting text in a field can end outside the dialog, which also counts as a
// click there. Close only when the press began outside, or a draft is lost.
let pressedOutside=false;
panel.onpointerdown=e=>{pressedOutside=outsidePanel(e);};
panel.onclick=e=>{if(pressedOutside&&outsidePanel(e))panel.close();};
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
  $("remove").hidden=!(preview||selected)?.added;
  for(const id of ["recap","showSentence"])$(id).checked=prefs[id];
  showPanel("settings","Settings");
};
for(const id of ["recap","showSentence"])$(id).onchange=()=>{prefs[id]=$(id).checked;persist();};
$("remove").onclick=()=>{
  $("confirmation").textContent="Remove “"+(preview||selected).title+"” from your library?";
  showPanel("deleteCopy","Remove book");
};
$("confirm").onclick=()=>command(async()=>{
  const book=preview||selected,key=book.key;
  if(active()&&book===selected)await stop();
  await api("/library/book?key="+key,"DELETE");
  if(book.art)URL.revokeObjectURL(book.art);
  delete prefs.profiles[key];
  prefs.marks=prefs.marks.filter(m=>m.key!==key);
  prefs.favorites=prefs.favorites.filter(k=>k!==key);
  prefs.recent=prefs.recent.filter(k=>k!==key);
  prefs.finished=prefs.finished.filter(k=>k!==key);
  prefs.selected=prefs.recent[0]||"";
  persist();
  await loadBooks(book===selected?prefs.selected:selected.key);
  panel.close();choosePage("all");notice("Library copy removed");
});
$("about").onclick=async()=>{
  showPanel("info","About");
  try{$("licenses").textContent=await (await fetch("/assets/licenses.txt")).text();}catch(e){report(e);}
};
const cloudBooks=new Set();
function chosenVoice(){
  const id=$("voice").value;
  if($("engine").value!=="windows"&&!id)throw Error(loadingVoices?"Loading voices…":"Reload the voice list and try again.");
  if(id.startsWith("chirp:")){
    if(!$("cloudConsent").checked)throw Error("Allow Google to read this book or choose an offline voice.");
    cloudBooks.add(selected.key);
  }
  return id;
}
function showVoices(preferred){
  const provider=$("engine").value;
  const online=provider==="chirp";
  const windows=provider==="windows";
  $("languageChoice").hidden=windows;
  $("voiceHint").hidden=windows;
  $("cloudLabel").hidden=!online;
  $("voiceHint").textContent=online
    ?"Preview and playback send book text to Google Cloud and may incur charges. Requires Google Cloud application default credentials."
    :"Runs on this PC. For first use, run Install-Supertonic.ps1 from Folio’s scripts folder to download the voices.";
  const prefix=provider+":"+$("voiceLanguage").value+":";
  $("voice").replaceChildren();
  if(windows)$("voice").append(new Option("System default",""));
  for(const id of voiceNames||[]){
    if(windows?/^(supertonic|chirp):/.test(id):!id.startsWith(prefix))continue;
    const voice=windows?id:id.slice(prefix.length);
    const option=document.createElement("option");
    option.value=id;option.textContent = voice;
    $("voice").append(option);
    if(id===preferred)option.selected=true;
  }
}
function setVoice(id){
  const match=/^(supertonic|chirp):(ru|uk):/.exec(id);
  $("engine").value=match?.[1]||"windows";
  if(match)$("voiceLanguage").value=match[2];
  showVoices(id);
}
$("engine").onchange=()=>showVoices(prefs.voice);
$("voiceLanguage").onchange=()=>showVoices($("voice").value.replace(/:(ru|uk):/,":"+$("voiceLanguage").value+":"));
$("cloudConsent").onchange=()=>{
  if($("cloudConsent").checked)return;
  cloudBooks.delete(selected.key);
  sampleRequest?.abort();
  if(active()&&activeVoice.startsWith("chirp:"))stop().catch(report);
};
function chooseVoice(){
  if(!voiceNames)loadVoices();
  setVoice(active()?activeVoice:prefs.voice);
  $("cloudConsent").checked=cloudBooks.has(selected.key);
  $("rate").value=prefs.rate;
  $("vol").value=prefs.volume;
  $("chunk").value=prefs.chunk;
  paintRange($("vol"));
  showPanel("options","Voice & playback");
}
$("voiceButton").onclick=$("speaking").onclick=chooseVoice;
async function adjust(opts) {
  if(volumeUpdate)await volumeUpdate;
  const changed=["chunk","rate","voice"].some(k=>Object.hasOwn(opts,k)&&opts[k]!==prefs[k])||
    (active()&&Object.hasOwn(opts,"voice")&&opts.voice!==activeVoice);
  if(changed&&active())await restart(undefined,false,{...prefs,...opts});
  else if(active()&&opts.volume!==prefs.volume)await api("/library/volume","PUT",{volume:opts.volume});
  if(changed)measuredSpeed=0;
  Object.assign(prefs,opts);
  if(Object.hasOwn(opts,"voice"))Object.assign(profile(selected),{voice:prefs.voice,rate:prefs.rate});
  persist();panel.close();
}
$("testVoice").onclick=()=>command(async()=>{
  const voice=chosenVoice();
  const resume=state==="playing";
  const request=sampleRequest=new AbortController();
  $("testVoice").textContent="Playing sample…";
  try{
    if(resume)onPlayback(await api(base+"/pause","POST"));
    await api("/library/preview","POST",{voice,rate:+$("rate").value,volume:+$("vol").value,
      sample:textMap.preview(pos())},request.signal);
  }catch(e){if(e.name!=="AbortError")throw e;}
  finally{
    sampleRequest=null;
    $("testVoice").replaceChildren(icon("headphones"),document.createTextNode("Preview voice"));
    if(resume&&state==="paused")await resumeReading();
  }
});
$("apply").onclick=()=>command(()=>adjust({voice:chosenVoice(),rate:+$("rate").value,volume:+$("vol").value,chunk:+$("chunk").value}));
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
  if(loadingVoices)return;
  loadingVoices=true;
  $("retryVoices").disabled=true;
  try{
    const response=await api("/api/v1/voices");
    voiceNames=new Set(response.voices.map(v=>v.name));
    if(!voiceNames.has(prefs.voice))prefs.voice="";
    $("retryVoices").hidden=true;
    if(panel.open&&!$("options").hidden){
      showVoices(active()?activeVoice:prefs.voice);
      $("error").textContent="";
    }else setVoice(prefs.voice);
  }catch{
    $("retryVoices").hidden=false;
    report(Error("Voice list unavailable. Reload voices or use the Windows default."));
  }finally{
    loadingVoices=false;
    $("retryVoices").disabled=false;
  }
}
$("retryVoices").onclick=loadVoices;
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
  if(!file)return;
  if(panel.open&&!$("edit").hidden){
    $("imageFile").files=e.dataTransfer.files;
    $("imageFile").onchange();
  }else if(!panel.open||!$("add").hidden){$("upload").click();selectFile(file);}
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
// The original import and its content key never change when editing a cover.
let draft, originalBook, draftImage, coverJob=0;
function clearDraft(){
  coverJob++;
  if(draftImage && draft?.art)URL.revokeObjectURL(draft.art);
  draftImage=undefined;draft=null;originalBook=null;
}
function paintDraft(){
  draft.title=$("editTitle").value.trim()||"Untitled";
  draft.author=$("editAuthor").value.trim();
  draft.palette=+$("palette").value;draft.design=+$("design").value;
  cover($("sampleCover"),draft);
  $("clearImage").hidden=!draft.art;
}
$("editBook").onclick=()=>{
  clearDraft();
  originalBook={...(preview||selected)};
  draft={...originalBook};
  $("editTitle").value=draft.title;$("editAuthor").value=draft.author;
  $("design").value=draft.design;$("palette").value=draft.palette;
  $("imageFile").value="";
  paintDraft();showPanel("edit","Edit book");
};
for(const id of ["editTitle","editAuthor","design","palette"])$(id).oninput=paintDraft;
async function jacket(file){
  if(!["image/jpeg","image/png","image/webp"].includes(file.type)||file.size>12*1024*1024)
    throw Error("Choose a JPEG, PNG or WebP image up to 12 MB.");
  const image=await createImageBitmap(file);
  const canvas=document.createElement("canvas");
  canvas.width=480;canvas.height=720;
  const ctx=canvas.getContext("2d");
  ctx.fillStyle="#fff";ctx.fillRect(0,0,480,720);
  const scale=Math.max(480/image.width,720/image.height);
  const w=image.width*scale,h=image.height*scale;
  ctx.drawImage(image,(480-w)/2,(720-h)/2,w,h);
  image.close();
  return new Promise((resolve,reject)=>canvas.toBlob(b=>b?resolve(b):reject(Error("Could not prepare image.")),"image/jpeg",.9));
}
function changeArt(blob){
  if(draftImage)URL.revokeObjectURL(draft.art);
  draftImage=blob;
  draft.art=blob?URL.createObjectURL(blob):null;
  paintDraft();
}
$("clearImage").onclick=()=>{$("imageFile").value="";changeArt(null);};
$("imageFile").onchange=async()=>{
  const file=$("imageFile").files[0];
  if(!file)return;
  const job=++coverJob;
  const save=$("edit").querySelector(".primary");
  save.disabled=true;$("error").textContent="";
  try{
    const blob=await jacket(file);
    if(job===coverJob)changeArt(blob);
  }catch(e){if(job===coverJob)report(e);}
  finally{save.disabled=false;}
};
$("edit").onsubmit=e=>{
  e.preventDefault();
  if(!$("editTitle").value.trim()){$("error").textContent="Enter a title.";return;}
  command(async()=>{
    const item=draft, image=draftImage, changes=bookChanges(originalBook,item);
    const b=books.find(v=>v.key===item.key);
    if(image!==undefined){
      await api("/library/cover?key="+b.key,image?"PUT":"DELETE",image||undefined);
      if(b.art)URL.revokeObjectURL(b.art);
      b.art=image?URL.createObjectURL(image):null;
      b.hasCover=!!image;
    }
    Object.assign(profile(b),changes);
    Object.assign(b,changes);
    // Close first: a message about a failed save would vanish with the dialog.
    displayBook(selected);shelf();panel.close();await persist();
  });
};
const scrollText=$("scrollText");
let lines=[],lit=null,nextStart=0;
function applyPaper(){
  $("reader").dataset.paper=prefs.paper;
  $("passage").style.setProperty("--size",prefs.size+"px");
  $("passage").style.setProperty("--leading",prefs.leading);
  $("passage").style.setProperty("--measure",prefs.measure+"px");
  $("passage").style.fontFamily=({serif:"var(--big)",sans:"var(--font)",classic:"Georgia,serif"})[prefs.face];
  for(const id of ["face","measure","leading","focusLines"])$(id).value=prefs[id];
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
  nextStart=end??textMap.pageBoundary(start+7200);
  const fragment=document.createDocumentFragment();
  lit=null;
  lines=[];
  for(const {segment,from,word,end} of textMap.sentences(start,nextStart)){
    const span=element("span","",segment);
    if(segment.trim()){
      span.title="Play from this sentence";
      // A long sentence may still span pages. Resolve its start with the
      // same context used by the repeat button, not just the visible text.
      const firstOnPage=start>0&&!lines.length;
      span.onclick=()=>{
        // Selecting a quote to copy is not a request to play from it.
        if(!getSelection().isCollapsed)return;
        command(async()=>{
          setFollow(true);
          await seek(firstOnPage?textMap.sentence(word):word,true,true);
        });
      };
      lines.push({start:from,end,span});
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
    fillPage(textMap.pageBoundary(at-2100));
    force=true;
  }
  const hit=lines.find(l=>at<l.end);
  if(!hit||hit===lit&&!force)return;
  lit?.span.classList.remove("active");
  lit=hit;
  hit.span.classList.add("active");
  const center=lines.indexOf(hit), n=+prefs.focusLines;
  const low=Math.max(0,Math.min(center-Math.floor(n/2),lines.length-n));
  lines.forEach((line,i)=>line.span.classList.toggle("dimmed",n>0&&(i<low||i>=low+n)));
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
function moveText(direction,paragraph=false){
  command(async()=>{
    const origin=following?pos():lines.find(l=>l.span.getBoundingClientRect().bottom>scrollText.getBoundingClientRect().top)?.start??pageStart;
    const target=paragraph?textMap.paragraph(origin,direction):textMap.sentence(origin,direction);
    await seek(target,direction===0,true);
  });
}
$("repeat").onclick=()=>moveText(0);
$("prevParagraph").onclick=()=>moveText(-1,true);
$("nextParagraph").onclick=()=>moveText(1,true);
scrollText.addEventListener("keydown",e=>{
  if(e.ctrlKey||e.altKey||e.metaKey)return;
  if(["PageUp","PageDown","Home","End"].includes(e.key)){browse();return;}
  const dir=({ArrowLeft:-1,ArrowRight:1,ArrowDown:1,ArrowUp:-1,Enter:0})[e.key];
  if(dir===undefined&&e.code!=="Space")return;
  e.preventDefault();e.stopPropagation();
  if(e.repeat)return;
  if(e.code==="Space")toggle();else moveText(dir,e.key==="ArrowUp"||e.key==="ArrowDown");
});
$("read").onclick=()=>preview?spotlight(selected):showReader(true);
$("back").onclick=()=>{showReader(false);$("read").focus({preventScroll:true});};
$("follow").onclick=()=>{setFollow(true);readPage(pos(),true);};
$("prevPage").onclick=()=>{browse();fillPage(textMap.pageBoundary(pageStart-7200),pageStart);scrollText.scrollTop=scrollText.scrollHeight;};
$("nextPage").onclick=()=>{browse();fillPage(nextStart);scrollText.scrollTop=0;};
$("typeStyle").onclick=()=>showPanel("readingPrefs","Reading appearance");
for(const id of ["larger","smaller"])$(id).onclick=()=>{
  prefs.size=Math.min(36,Math.max(16,prefs.size+(id==="larger"?2:-2)));
  applyPaper();persist();readPage(pos(),true);
};
for(const id of ["face","leading","measure","focusLines"])$(id).onchange=()=>{
  prefs[id]=$(id).value;applyPaper();persist();readPage(pos(),true);
};
document.querySelectorAll("[data-paper]").forEach(b=>b.onclick=()=>{
  prefs.paper=b.dataset.paper;applyPaper();persist();
});
let windowTransition=Promise.resolve();
let miniLine=null;
function updateMini(){
  $("miniSentence").hidden=!compact||!prefs.showSentence;
  if($("miniSentence").hidden)return;
  if(miniLine && pos()>=miniLine.start && pos()<miniLine.end)return;
  const start=textMap.sentence(pos()), next=textMap.sentence(pos(),1);
  const end=next>start?next:selected.size;
  miniLine={start,end};
  const text=new TextDecoder().decode(data.subarray(start,Math.min(start+1300,end)));
  $("miniSentence").textContent=text.trim().replace(/\s+/g," ");
}
function miniPlayer(enabled,pinned=prefs.pinned){
  if(!desktop||!selected)return;
  if(enabled&&!$("cinema").hidden)showCinema(false);
  windowTransition=windowTransition.then(async()=>{
    await api("/library/mini","PUT",{enabled,pinned});
    compact=enabled;
    if(prefs.pinned!==pinned){prefs.pinned=pinned;persist();}
    document.body.classList.toggle("compact",enabled);
    $("restore").hidden=$("pinWindow").hidden=!enabled;
    $("pinWindow").setAttribute("aria-pressed",pinned);
    render();
    $(enabled?"restore":"compact").focus({preventScroll:true});
  }).catch(report);
}
$("compact").hidden=$("sentenceSetting").hidden=!desktop;
$("compact").onclick=()=>miniPlayer(true);
$("restore").onclick=()=>miniPlayer(false);
$("pinWindow").onclick=()=>miniPlayer(true,!prefs.pinned);
function mediaAction(action){
  if(!selected||busy||panel.open)return;
  if(action==="play"&&state!=="playing"||action==="pause"&&state==="playing")toggle();
  else if(action==="stop")$("stop").click();
  else if(action==="previoustrack"||action==="seekbackward")skip(-15);
  else if(action==="nexttrack"||action==="seekforward")skip(15);
}
if(mediaSession){
  for(const id of ["play","pause","stop","previoustrack","nexttrack","seekbackward","seekforward"]){
    try{mediaSession.setActionHandler(id,()=>mediaAction(id));}catch{}
  }
}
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
  if(desktop){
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
  if(compact&&e.key==="Escape"){miniPlayer(false);return;}
  if(!panel.open&&e.key.startsWith("Media")){
    const id=({MediaPlayPause:"toggle",MediaStop:"stop",MediaTrackNext:"forward",MediaTrackPrevious:"rewind"})[e.key];
    if(id){e.preventDefault();if(!e.repeat)$(id).click();return;}
  }
  if(!panel.open&&e.key==="Escape"){if(!$("cinema").hidden)showCinema(false);else if(!$("reader").hidden)$("back").click();return;}
  if(panel.open||e.ctrlKey||e.altKey||e.metaKey)return;
  const target=e.target.closest("button,input,select,textarea");
  const control=playerKey(e.code,target,byMouse);
  if(!control)return;
  e.preventDefault();
  if(target?.tagName==="BUTTON")target.blur();
  if(!e.repeat)$(control).click();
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
function cleanPrefs(saved){
  const prefs={...structuredClone(defaults),...saved};
  for(const key of ["recent","favorites","marks","finished"])if(!Array.isArray(prefs[key]))prefs[key]=[];
  if(!prefs.profiles||typeof prefs.profiles!=="object"||Array.isArray(prefs.profiles))prefs.profiles={};
  prefs.marks=prefs.marks.filter(m=>m&&typeof m.key==="string"&&Number.isSafeInteger(m.byte)&&m.byte>=0);
  for(const id of ["face","leading","measure","focusLines"])if(![...$(id).options].some(o=>o.value===prefs[id]))prefs[id]=defaults[id];
  if(!["paper","ivory","night","midnight"].includes(prefs.paper))prefs.paper=defaults.paper;
  if(!Number.isInteger(prefs.size)||prefs.size<16||prefs.size>36)prefs.size=24;
  if(![120,250,400].includes(prefs.chunk))prefs.chunk=250;
  if(!Object.hasOwn(rates,prefs.rate))prefs.rate=0;
  if(!Number.isInteger(prefs.volume)||prefs.volume<0||prefs.volume>100)prefs.volume=100;
  if(typeof prefs.voice!=="string")prefs.voice="";
  return prefs;
}
async function init(){
  $("upload").disabled=true;
  if(!apiToken)throw Error(problems.api_token_required);
  // F5 starts the page over, but the window would stay full screen or compact.
  if(desktop)windowTransition=windowTransition.then(async()=>{
    await api("/library/fullscreen","PUT",{enabled:false});
    await api("/library/mini","PUT",{enabled:false});
  }).catch(()=>{});
  // Antivirus software can hold the file for a moment. If it stays unreadable,
  // start with defaults and leave it alone until savePrefs manages to read it.
  let first=null;
  for(let attempt=0;!first&&attempt<4;attempt++){
    if(attempt)await new Promise(done=>setTimeout(done,250));
    first=await readPrefs().catch(()=>null);
  }
  prefs=cleanPrefs(first?.value);
  syncedPrefs=structuredClone(prefs);
  prefsTag=first?first.tag:null;
  repairPrefs=!!first?.recovered;
  if(!first)notice("Your bookmarks and settings could not be read. The saved file has not been changed.",true);
  else if(first.recovered)notice(first.recovered==="backup"?"The settings file was damaged. Folio restored the previous copy.":
    "The settings file was damaged and could not be restored. Folio will keep a copy of it.",true);
  $("theme").value=prefs.theme;
  $("sort").value=prefs.sort;
  theme();
  defaultSpeech={voice:prefs.voice,rate:prefs.rate};
  const last=prefs.recent[0]||prefs.selected;
  try{await loadBooks(last);}catch(e){
    const items=await api("/library/books");
    const fallback=items.find(b=>b.key!==last);
    if(!fallback)throw e;
    await loadBooks(fallback.key);
    notice("Could not restore the last book. Your saved place was left unchanged.");
  }
  ready=true;
  if(repairPrefs)persist();
  $("upload").disabled=false;
  subscribe();
  loadVoices();
}
init().catch(e=>{$("mode").textContent="Library unavailable";report(e);});
