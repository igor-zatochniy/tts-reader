const test=require("node:test");
const assert=require("node:assert/strict");
const TextMap=require("./assets/navigation.js");

const encode=text=>new TextEncoder().encode(text);
const map=text=>new TextMap(text,encode(text));

test("scrubbing through blank lines stays on the last word of the current chapter",()=>{
  for(const gap of ["\n\n","\r\n\r\n","\n \t \n"," \u00a0\u2003\n\n"]){
    const first="Глава 1\nПервая страница. Последняя.", second="Глава 2\nКінець.";
    const book=map(first+gap+second+gap), next=encode(first+gap).length;
    assert.equal(book.word(next-1),encode("Глава 1\nПервая страница. ").length);
    assert.equal(book.word(next),next);
    assert.equal(book.at(1),next+encode("Глава 2\n").length);
    assert.equal(book.excerpt(book.at(1)),"Кінець.");
    assert.equal(book.preview(book.bytes.length-1),"Глава 1 Первая страница. Последняя. Глава 2 Кінець.");
    assert.equal(book.position(book.bytes.length),book.bytes.length);
  }
});

test("word, preview and paragraph offsets respect Unicode spaces in UTF-8",()=>{
  for(const gap of ["\u00a0","\u202f","\u2003","\u3000","\t"]){
    const first="Вступ.\n"+gap, next=first+"Їжак 🦔"+gap;
    const book=map(next+"біжить.\n"+gap+"Конец.");
    const at=encode(next).length;
    assert.equal(book.word(at+3),at);
    assert.equal(book.excerpt(at,6),"біжить…");
    assert.equal(book.preview(encode(first+"Їжак 🦔").length),"біжить. Конец.");
    assert.equal(book.paragraph(0,1),encode(first).length);
    assert.equal(book.paragraph(book.bytes.length,-1),encode(first).length);
  }
});

test("page breaks preserve embedded UTF-8 BOM characters and offsets",()=>{
  const first="Текст.\n", next="\uFEFFЇжак. ", text=first+next+"Кінець.";
  const book=map(text), start=encode(first).length;
  const parts=book.sentences(start,book.bytes.length);
  assert.equal(parts.map(p=>p.segment).join(""),text.slice(first.length));
  assert.equal(parts[0].word,start+3);
  assert.equal(parts.at(-1).word,encode(first+next).length);
});

test("preview at EOF or in trailing whitespace reads the beginning without moving the cursor",()=>{
  const book=map(" ".repeat(400)+"Початок. Кінець.\r\n\r\n");
  const end=book.bytes.length;
  assert.equal(book.preview(end),"Початок. Кінець.");
  assert.equal(book.preview(end-1),"Початок. Кінець.");
  assert.equal(book.preview(400+encode("Початок. ").length),"Кінець.");
  assert.equal(book.position(end),end);
  assert.equal(Array.from(map("📖".repeat(200)).preview(800)).length,73);
});

test("exact positions preserve EOF without changing seekable word boundaries",()=>{
  for(const text of ["The end.","Кінець 📚"]){
    const book=map(text), end=book.bytes.length;
    assert.equal(book.position(end),end);
    assert.equal(book.fraction(book.position(end)),1);
    assert.ok(book.word(end)<end);
    assert.equal(book.position(end-1),book.boundary(end-1));
  }
});

test("a sentence can start more than 8192 bytes before the visible page",()=>{
  const prefix="This is a sentence. ".repeat(250);
  const line="We took "+"many ".repeat(2320)+"steps. ";
  const book=map(prefix+line+"The end.");
  const page3=book.pageBoundary(book.pageBoundary(7200)+7200);
  assert.ok(page3>prefix.length+8192);
  assert.equal(book.sentence(page3),prefix.length);
  assert.equal(book.sentence(page3,-1),prefix.length-20);
  assert.equal(book.sentence(prefix.length,1),prefix.length+line.length);
  const utf=map("Вступ. Слово "+"слово ".repeat(4000)+"Кінець.");
  assert.equal(utf.sentence(36000),encode("Вступ. ").length);
});

test("a quote from widely spaced text is whole and has no broken characters",()=>{
  for(let gap=20;gap<80;gap++){
    const lines=Array.from({length:40},(_,i)=>"Розділ "+(i+1)+" ".repeat(gap)+(10*i+3));
    const text=lines.join("\n"), book=map(text), words=text.replace(/\s+/g," ");
    for(const length of [72,78,90]){
      const quote=book.excerpt(0,length);
      assert.ok(quote.endsWith("…")&&words.startsWith(quote.slice(0,-1)),quote);
      assert.ok(Array.from(quote).length>length-10,quote);
    }
    assert.equal(book.excerpt(encode(lines.slice(0,-1).join("\n")+"\n").length),lines.at(-1).replace(/\s+/g," "));
  }
});

test("English ordinal chapter headings continue past the twelfth",()=>{
  const names="Eleventh Twelfth Thirteenth Fourteenth Fifteenth Sixteenth Seventeenth Eighteenth Nineteenth Twentieth Twenty-first Twenty-second Thirtieth".split(" ");
  for(const article of ["","the "]){
    const titles=names.map(name=>"Chapter "+article+name);
    assert.deepEqual(TextMap.findHeadings(titles.join("\nA tale.\n")).map(h=>h.title),titles);
  }
});

test("sentences and paragraphs use UTF-8 byte positions",()=>{
  const first="Їжак 🦔 біжить. ", second="Ще одне речення.\r\n\r\n";
  const text=first+second+"  Розділ 2.\nОстанній абзац.";
  const book=map(text), next=encode(first).length, paragraph=encode(first+second+"  ").length;
  assert.equal(book.sentence(0,1),next);
  assert.equal(book.sentence(next+4),next);
  assert.equal(book.sentence(next,-1),0);
  assert.equal(book.paragraph(next,1),paragraph);
  assert.equal(book.paragraph(paragraph,-1),0);
  assert.equal(book.paragraph(text.indexOf("Ї"),-1),0);
  assert.match(book.excerpt(paragraph),/^Розділ 2/);
  assert.equal(book.sentences(0,book.bytes.length).map(s=>s.segment).join(""),text);
});

test("timeline stays monotone across block boundaries and scripts",()=>{
  for(const count of [1,31,32,33,64,65,129]){
    const book=map(Array.from({length:count},(_,i)=>i%3?"sky":"українська").join(" "));
    assert.equal(book.fraction(0),0);
    assert.equal(book.fraction(book.bytes.length),1);
    let previous=0;
    for(let i=0;i<=1000;i++){
      const pos=book.at(i/1000);
      assert.ok(pos>=previous&&pos<book.bytes.length);
      assert.notEqual(book.bytes[pos]&192,128);
      previous=pos;
    }
  }
});

test("equal word counts get equal time even with different byte lengths",()=>{
  const a="набережна ".repeat(32),b="a ".repeat(32);
  const book=map(a+b);
  assert.equal(book.fraction(encode(a).length),.5);
  assert.equal(book.at(.5),encode(a).length);
  assert.equal(book.at(-1),0);
  assert.ok(book.at(2)<book.bytes.length);
});

test("a long word never cuts a multibyte character or a surrogate pair",()=>{
  const book=map("📚".repeat(5000));
  assert.equal(book.boundary(3),0);
  assert.equal(book.word(701),700);
  assert.equal(book.excerpt(0,3),"📚📚📚…");
});

test("sentences follow the rules shared with speech",()=>{
  for(const {text,sentences} of require("../testdata/sentences.json")){
    const book=map(text), found=book.sentences(0,book.bytes.length);
    assert.equal(found.map(s=>s.segment).join(""),text);
    assert.deepEqual(found.map(s=>s.segment.trim()).filter(Boolean),sentences);
  }
});

test("a step forward passes the whole sentence after an abbreviation",()=>{
  const first="“My dear Mr. Bennet,” said his lady. ";
  const book=map(first+"Mr. Bennet replied that he had not. “But it is,” returned she.");
  assert.equal(book.sentence(0,1),encode(first).length);
  assert.match(book.excerpt(book.sentence(0,2)),/^“But it is/);
});

test("a page break after Mr. keeps the whole sentence on the next page",()=>{
  const prefix="This is a sentence. ".repeat(358);
  const line="On a very cold and windy day we met Mr. Jackson on a little bridge. ";
  const book=map(prefix+line+"Another sentence. ".repeat(500));
  assert.equal(encode(prefix+line.split("Jackson")[0]).length,7200);
  const split=book.pageBoundary(7200);
  assert.equal(split,7160);
  const first=book.sentences(split,book.pageBoundary(split+7200))[0];
  assert.equal(first.segment,line);
  assert.equal(first.word,book.sentence(7200));
  assert.equal(book.pageBoundary(split-7200),0);
});

test("the first visible word of a long sentence can seek into the previous page",()=>{
  const prefix="This is a sentence. ".repeat(250);
  const book=map(prefix+"On a very long day "+"cold ".repeat(439)+"Mr. Jackson stopped. More text.");
  const split=book.pageBoundary(7200);
  const first=book.sentences(split,book.bytes.length)[0];
  assert.ok(first.word>prefix.length);
  assert.equal(book.sentence(first.word),encode(prefix).length);
});

test("page boundaries keep multibyte text intact and always advance",()=>{
  for(const text of ["Їжак 🦔 біжить. ".repeat(1300),"📚".repeat(6000),"A."+" ".repeat(17000)+"B."]){
    const book=map(text), parts=[];
    for(let pos=0;pos<book.bytes.length;){
      const end=book.pageBoundary(pos+7200);
      assert.ok(end>pos&&end<=book.bytes.length);
      assert.notEqual(book.bytes[end]&192,128);
      parts.push(...book.sentences(pos,end).map(s=>s.segment));
      pos=end;
    }
    assert.equal(parts.join(""),text);
  }
});

test("the eleventh chapter is recognized in both Russian and Ukrainian",()=>{
  const titles=["Глава десятая","Глава одиннадцатая","Глава двенадцатая","Розділ одинадцятий"];
  assert.deepEqual(TextMap.findHeadings(titles.join("\nТекст.\n")).map(h=>h.title),titles);
});

test("initial whitespace belongs to chapter one, real opening text stays separate",()=>{
  const body="   Chapter One\n\nA story.\n\n  Chapter Two\n\nThe end.";
  for(const prefix of ["","\r\n\t ","\uFEFF  "]){
    const text=prefix+body, headings=TextMap.findHeadings(text);
    assert.equal(headings[0].index,0);
    assert.equal(headings[1].index,text.indexOf("Chapter Two"));
  }
  assert.equal(TextMap.findHeadings("Intro.\n"+body)[0].index,10);
});

test("chapter headings in words, numbers and three languages",()=>{
  const titles=text=>TextMap.findHeadings(text).map(h=>h.title);
  assert.deepEqual(titles("Chapter One\n\nText.\n\nCHAPTER TWENTY-ONE: The End\n\nText."),["Chapter One","Chapter TWENTY-ONE · The End"]);
  assert.deepEqual(titles("CHAPTER I.\n\nText.\n\n   Chapter 2. Loomings\r\n\r\nText."),["Chapter I","Chapter 2 · Loomings"]);
  assert.deepEqual(titles("Розділ перший\n\nТекст.\n\nРозділ двадцять п’ятий\n\nТекст.\n\nЕпілог\n\nТекст."),["Розділ перший","Розділ двадцять п’ятий","Епілог"]);
  assert.deepEqual(titles("Глава первая\n\nТекст.\n\nЧасть 2. Дорога\n\nТекст."),["Глава первая","Часть 2. Дорога"]);
  assert.deepEqual(titles("# Intro\n\nText.\n\n## Next\n\nText."),["Intro","Next"]);
});

test("ordinary sentences and contents pages are not chapters",()=>{
  const titles=text=>TextMap.findHeadings(text).map(h=>h.title);
  assert.deepEqual(titles("Part 2 of the plan was simple, he said.\nPart one was over.\nЧастина перша закінчилася.\nPart I went home."),[]);
  const contents="Contents\nPart One\nChapter 1\nChapter 2 .... 7\n\n", body="Part One\n\nChapter 1\n\nText.\n\nChapter 2\n\nText.";
  const found=TextMap.findHeadings(contents+body);
  assert.deepEqual(found.map(h=>h.title),["Part One","Chapter 1","Chapter 2"]);
  assert.equal(found[0].index,contents.length);
});
