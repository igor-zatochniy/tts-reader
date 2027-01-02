"use strict";

// Intl.Segmenter knows punctuation, but not that "Mr." needs a name after it or
// that a text file may wrap its lines. internal/chunk/sentence.go applies the
// same rules to speech; testdata/sentences.json keeps the two in step.
const shortTitle=/(?:^|[^\p{L}\p{N}])(?:Mr|Mrs|Ms|Mme|Mlle|Messrs|Dr|Prof|Capt|Col|Gen|Lt|Maj|Sgt|Cpl|Rev|Hon|St|Mt|Gov|Sen)\.$/u;
const shortWord=/(?:^|[^\p{L}\p{N}])(?<!\d\s?)(?:п|пп|ім|им|вул|ул|просп|пл|проф|акад|доц|св|гр|тов|м|г|див|рис|табл)\.$/iu;
const initial=/(?:^|[^\p{L}\p{N}])(?![IЯ]\.)\p{Lu}\.$/u;
const numberSign=/(?:^|[^\p{L}\p{N}])(?:No|Nos|№)\.$/u;
const sentenceStop=/[.!?…]["”’»')\]]*$/u;
const wrappedLine=45;
function sentenceContinues(text,next){
  const body=text.trimEnd(), breaks=(text.slice(body.length).match(/\n/g)||[]).length;
  if(!body||!next.trim()||breaks>1)return false;
  if(shortTitle.test(body))return true;
  const lower=/^[\s—–-]*\p{Ll}/u.test(next);
  const line=body.length-body.lastIndexOf("\n")-1;
  if(breaks&&!lower&&(line<wrappedLine||line>100))return false;
  if(lower||shortWord.test(body)||initial.test(body)||numberSign.test(body)&&/^\s*\d/.test(next))return true;
  return breaks===1&&!sentenceStop.test(body);
}

const ordinals="one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|(?:twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety)(?:[- ](?:one|two|three|four|five|six|seven|eight|nine|first|second|third|fourth|fifth|sixth|seventh|eighth|ninth))?|"+
  "(?:the )?(?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|eleventh|twelfth|thirteenth|fourteenth|fifteenth|sixteenth|seventeenth|eighteenth|nineteenth|last|"+
  "(?:twent|thirt|fort|fift|sixt|sevent|eight|ninet)(?:ieth|y[- ](?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth)))|"+
  // Ukrainian and Russian ordinals, one or two words: перший, двадцять друга, двадцать первая.
  "(?:(?:двадцять|тридцять|сорок|п[’'ʼ]ятдесят|двадцать|тридцать|пятьдесят) )?(?:перш|друг|трет|четверт|п[’'ʼ]ят|шост|сьом|восьм|дев[’'ʼ]ят|десят|(?:оди|два|три|чотир|п[’'ʼ]ят|шіст|сім|вісім|дев[’'ʼ]ят)надцят|двадцят|тридцят|"+
  "перв|втор|четвёрт|пят|шест|седьм|девят|(?:один|две|три|четыр|пят|шест|сем|восем|девят)надцат|двадцат|тридцат)(?:ий|ій|а|я|ый|ой|ая|ья)|остання|останній|последняя";
const headingLine=new RegExp("^[ \\t\\uFEFF]*(?:(?:chapter|part|book|розділ|частина|глава|часть|книга)[ \\t]+(?:\\d+|[IVXLCDM]+|"+ordinals+")(?![\\p{L}\\p{N}’'ʼ]).*"+
  "|(?:prologue|epilogue|пролог|епілог|эпилог)[ \\t]*[.:]?[ \\t]*|#{1,3}[ \\t]+.+)$","gimu");
const headingNumber=new RegExp("^(\\S+)[ \\t]+(\\d+|[IVXLCDM]+|"+ordinals+")(?![\\p{L}\\p{N}’'ʼ])(.*)$","iu");

// Chapter headings as {index,title}. "Part 2 of the plan was simple" is a
// sentence, and entries of a contents page give way to the chapters themselves.
function findHeadings(text){
  const found=[];
  for(const m of text.matchAll(headingLine)){
    const line=m[0].trim(), index=m.index+m[0].length-m[0].trimStart().length, end=m.index+m[0].length;
    let title=line.replace(/^#+\s*/,""), id=title.toLowerCase();
    const parts=line.startsWith("#")?null:line.match(headingNumber);
    if(parts){
      const rest=parts[3];
      if(rest.trim()&&!/^\s*[.:;,)\]—–-]/u.test(rest)&&!/^\s+["“«'‘(]?[\p{Lu}\p{N}]/u.test(rest))continue;
      if(line.length>160)continue;
      id=(parts[1]+" "+parts[2]).toLowerCase();
      if(/^chapter$/i.test(parts[1])){
        const name=rest.replace(/^[\s.:—–-]+/u,"");
        title="Chapter "+parts[2]+(name?" · "+name:"");
      }
    }
    found.push({index,end,title:title.slice(0,116),id});
  }
  const last=new Map(found.map((h,i)=>[h.id,i]));
  return found.filter((h,i)=>{
    const next=found[i+1];
    return !(next&&last.get(h.id)>i&&!text.slice(h.end,next.index).trim());
  }).map(({index,title},i)=>({
    index:i===0&&!text.slice(0,index).trim()?0:index,
    title
  }));
}

// Positions in the API are UTF-8 bytes. Keep a sparse time map, and only
// segment sentences around the cursor, even for a 16 MiB import.
class TextMap {
  constructor(text,bytes) {
    this.bytes=bytes;
    this.encoder=new TextEncoder();
    // Imports strip the file BOM. A U+FEFF at a page boundary still occupies
    // three bytes in the book and must count towards the next sentence.
    this.decoder=new TextDecoder("utf-8",{ignoreBOM:true});
    this.segmenter=new Intl.Segmenter(undefined,{granularity:"sentence"});
    this.points=[0];
    this.firstWord=0;
    let count=0, start=0, offset=0;
    for(const match of text.matchAll(/\S+/gu)){
      if(!count&&match.index)this.firstWord=this.encoder.encode(text.slice(0,match.index)).length;
      if(count && count%32===0){
        offset+=this.encoder.encode(text.slice(start,match.index)).length;
        this.points.push(offset);
        start=match.index;
      }
      count++;
    }
    this.points.push(bytes.length);
    this.words=Math.max(1,count);
  }
  boundary(byte){
    let i=Math.max(0,Math.min(this.bytes.length-1,Math.floor(byte)));
    while(i>0 && (this.bytes[i]&192)===128)i--;
    return i;
  }
  // An exact saved place can be just past the final character. A word or
  // sentence lookup still needs the start of an actual UTF-8 character.
  position(byte){
    return byte===this.bytes.length?byte:this.boundary(byte);
  }
  space(at){
    const lead=this.bytes[at];
    if(lead<128)return lead<=32;
    return /^\s/u.test(this.decoder.decode(this.bytes.subarray(at,at+4)));
  }
  skipSpaces(at){
    while(at<this.bytes.length&&this.space(at)){
      do{at++;}while((this.bytes[at]&192)===128);
    }
    return at;
  }
  word(byte,limit=Infinity){
    // A timeline landing in whitespace belongs to the word on the left.
    // Never jump to the next chapter or save an empty book-ending excerpt.
    const at=this.boundary(byte);
    let i=at;
    while(i>0&&this.space(i)){
      if(at-i>=limit)return at;
      i=this.boundary(i-1);
    }
    const end=i;
    while(i>0){
      const prev=this.boundary(i-1);
      if(this.space(prev))break;
      if(end-prev>=128)return end;
      i=prev;
    }
    return i;
  }
  // Interpolate within a block, so a chapter with longer words or a
  // different alphabet doesn't distort the timing of the rest of the book.
  fraction(byte){
    let lo=0, hi=this.points.length-1;
    while(hi-lo>1){
      const mid=(hi+lo)>>1;
      if(this.points[mid]<=byte)lo=mid;else hi=mid;
    }
    const t=(byte-this.points[lo])/(this.points[hi]-this.points[lo]);
    return (32*lo+t*Math.min(32,this.words-32*lo))/this.words;
  }
  at(fraction){
    const n=Math.max(0,Math.min(1,fraction))*this.words;
    const i=Math.min(this.points.length-2,Math.floor(n/32));
    const t=(n-i*32)/Math.min(32,this.words-i*32);
    return this.word(this.points[i]+t*(this.points[i+1]-this.points[i]));
  }
  excerpt(byte,length=90){
    const at=this.word(byte);
    // Indents and aligned columns shrink to single spaces, so look further
    // until the quote is full. Never cut a character in half on the way.
    for(let size=length*4+4;;size*=2){
      const end=at+size<this.bytes.length?this.boundary(at+size):this.bytes.length;
      const text=this.decoder.decode(this.bytes.subarray(at,end)).trim().replace(/\s+/gu," ");
      const letters=Array.from(text);
      if(letters.length>length)return letters.slice(0,length).join("").trimEnd()+"…";
      if(end===this.bytes.length)return text;
    }
  }
  preview(byte){
    const start=this.skipSpaces(this.position(byte));
    return this.excerpt(start<this.bytes.length?start:this.firstWord,72);
  }
  sentences(start,end){
    const result=[], parts=[];
    let at=start;
    const text=this.decoder.decode(this.bytes.subarray(start,end));
    for(const {segment} of this.segmenter.segment(text)){
      if(parts.length&&sentenceContinues(parts.at(-1),segment))parts.push(parts.pop()+segment);
      else parts.push(segment);
    }
    for(const segment of parts){
      const from=at;
      at+=this.encoder.encode(segment).length;
      const word=from+this.encoder.encode(segment.match(/^\s*/u)[0]).length;
      result.push({from,word,end:at,segment});
    }
    return result;
  }
  sentence(byte,delta=0,localOnly=false){
    const at=this.boundary(byte);
    // The first segment of a partial window may be the middle of a sentence.
    // Grow only the missing side until we see a real break or the book edge.
    let left=8192,right=8192;
    for(;;){
      const start=this.word(Math.max(0,at-left),128);
      const end=at+right>=this.bytes.length?this.bytes.length:this.boundary(at+right);
      const list=this.sentences(start,end).filter(s=>s.word<s.end);
      const i=Math.max(0,list.findLastIndex(s=>s.word<=at));
      const target=i+delta;
      if(!localOnly&&start>0&&target<=0){left*=2;continue;}
      if(!localOnly&&end<this.bytes.length&&target>=list.length){right*=2;continue;}
      return list[Math.max(0,Math.min(list.length-1,target))]?.word??at;
    }
  }
  // Split before the sentence crossing the page edge. Bound the adjustment
  // so that even one long sentence or a run of spaces cannot stall paging.
  pageBoundary(byte){
    if(byte<=0)return 0;
    if(byte>=this.bytes.length)return this.bytes.length;
    const word=this.word(byte,1800);
    if(byte-word>1800)return this.boundary(byte);
    const start=this.sentence(word,0,true);
    return Math.abs(start-byte)<=1800?start:word;
  }
  paragraph(byte,delta){
    const b=this.bytes;
    let i=this.boundary(byte);
    const newline=n=>n===10||n===13;
    if(delta>0){
      while(i<b.length && !newline(b[i]))i++;
      i=this.skipSpaces(i);
      return i<b.length?i:this.boundary(byte);
    }
    while(i>0 && !newline(b[i-1]))i--;
    while(i>0){
      const prev=this.boundary(i-1);
      if(!this.space(prev))break;
      i=prev;
    }
    while(i>0 && !newline(b[i-1]))i--;
    i=this.skipSpaces(i);
    return i<b.length?i:0;
  }
}

if(typeof module!=="undefined")module.exports=Object.assign(TextMap,{findHeadings,sentenceContinues});
