"use strict";

// Two windows can save the same settings file. Merge what this window changed
// since its last read (base) into the version now on disk, book by book and
// bookmark by bookmark. Nothing here touches the page, so it runs in Node too.
const isObject=v=>!!v&&typeof v==="object"&&!Array.isArray(v);
function equalValues(a,b){
  if(Object.is(a,b))return true;
  if(Array.isArray(a)||Array.isArray(b))
    return Array.isArray(a)&&Array.isArray(b)&&a.length===b.length&&a.every((v,i)=>equalValues(v,b[i]));
  if(!isObject(a)||!isObject(b))return false;
  const keys=Object.keys(a);
  return keys.length===Object.keys(b).length&&keys.every(k=>Object.hasOwn(b,k)&&equalValues(a[k],b[k]));
}
function mergeFields(base,mine,theirs){
  const result={};
  for(const key of new Set([...Object.keys(theirs),...Object.keys(mine)])){
    const value=equalValues(base[key],mine[key])?theirs[key]:mine[key];
    if(value!==undefined)result[key]=value;
  }
  return result;
}
// Items this window added or moved to the front stay in front. The rest keeps
// the order on disk, without the items removed here.
function mergeItems(base,mine,theirs,id,merge){
  const list=v=>Array.isArray(v)?v:[];
  const index=v=>new Map(list(v).map(item=>[id(item),item]));
  const before=index(base), own=index(mine), saved=index(theirs), first=list(base).length?id(base[0]):undefined;
  const front=own.has(first)?[...own.keys()].indexOf(first):0;
  const lead=[...own].filter(([key],i)=>!before.has(key)||i<front);
  const leading=new Set(lead.map(([key])=>key));
  const rest=[...saved].filter(([key])=>!leading.has(key)&&(own.has(key)||!before.has(key)));
  return [...lead,...rest].map(([key,item])=>merge&&own.has(key)&&saved.has(key)
    ?merge(before.get(key),own.get(key),saved.get(key)):item);
}
function mergeBookmark(base={},mine,theirs){
  // Older forms submitted both fields, including an untouched, empty input.
  // Only an existing value can be deliberately cleared.
  const changes={...mine};
  for(const key of ["name","note"])if(base[key]===undefined&&changes[key]==="")delete changes[key];
  return mergeFields(base,changes,theirs);
}
function mergeProfiles(base,mine,theirs){
  const result={};
  for(const key of new Set([...Object.keys(theirs),...Object.keys(mine)])){
    const b=base[key], m=mine[key], t=theirs[key];
    if(b!==undefined&&(m===undefined||t===undefined&&equalValues(b,m)))continue;
    result[key]=isObject(m)&&isObject(t)?mergeFields(isObject(b)?b:{},m,t):m??t;
  }
  return result;
}
function mergeSettings(base,mine,theirs){
  const result=mergeFields(base,mine,theirs);
  for(const key of ["favorites","finished","recent"])result[key]=mergeItems(base[key],mine[key],theirs[key],v=>v);
  result.marks=mergeItems(base.marks,mine.marks,theirs.marks,m=>m.key+":"+m.byte,mergeBookmark);
  result.profiles=mergeProfiles(...[base,mine,theirs].map(v=>isObject(v.profiles)?v.profiles:{}));
  // Editing a bookmark from another window must not change the saved snapshot.
  return structuredClone(result);
}

if(typeof module!=="undefined")module.exports={mergeSettings,equalValues};
