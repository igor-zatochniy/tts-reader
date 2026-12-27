"use strict";

// Positions in the API are UTF-8 bytes. Keep a sparse time map, and only
// segment sentences around the cursor, even for a 16 MiB import.
class TextMap {
  constructor(text,bytes) {
    this.bytes=bytes;
    this.encoder=new TextEncoder();
    this.decoder=new TextDecoder();
    this.segmenter=new Intl.Segmenter(undefined,{granularity:"sentence"});
    this.points=[0];
    let count=0, start=0, offset=0;
    for(const match of text.matchAll(/\S+/gu)){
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
  word(byte){
    const at=this.boundary(byte);
    if(at===0)return 0;
    let i=at;
    while(i>0 && this.bytes[i-1]>32 && i>at-128)i--;
    if(i===at-128)return at;
    while(i<this.bytes.length && this.bytes[i]<=32)i++;
    return i===this.bytes.length?at:i;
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
    const text=this.decoder.decode(this.bytes.subarray(at,at+length*4+4)).trim().replace(/\s+/gu," ");
    const letters=Array.from(text);
    return letters.length>length?letters.slice(0,length).join("").trimEnd()+"…":text;
  }
  sentences(start,end){
    const result=[];
    let at=start;
    const text=this.decoder.decode(this.bytes.subarray(start,end));
    for(const {segment} of this.segmenter.segment(text)){
      const from=at;
      at+=this.encoder.encode(segment).length;
      const word=from+this.encoder.encode(segment.match(/^\s*/u)[0]).length;
      result.push({from,word,end:at,segment});
    }
    return result;
  }
  sentence(byte,delta=0){
    const at=this.boundary(byte);
    const start=this.word(Math.max(0,at-8192));
    const end=at+8192>=this.bytes.length?this.bytes.length:this.boundary(at+8192);
    const list=this.sentences(start,end).filter(s=>s.word<s.end);
    const i=Math.max(0,list.findLastIndex(s=>s.word<=at));
    return list[Math.max(0,Math.min(list.length-1,i+delta))]?.word??at;
  }
  paragraph(byte,delta){
    const b=this.bytes;
    let i=this.boundary(byte);
    const newline=n=>n===10||n===13;
    if(delta>0){
      while(i<b.length && !newline(b[i]))i++;
      while(i<b.length && b[i]<=32)i++;
      return i<b.length?i:this.boundary(byte);
    }
    while(i>0 && !newline(b[i-1]))i--;
    while(i>0 && b[i-1]<=32)i--;
    while(i>0 && !newline(b[i-1]))i--;
    while(i<b.length && b[i]<=32)i++;
    return i<b.length?i:0;
  }
}

if(typeof module!=="undefined")module.exports=TextMap;
