const test=require("node:test");
const assert=require("node:assert/strict");
const TextMap=require("./assets/navigation.js");

const encode=text=>new TextEncoder().encode(text);
const map=text=>new TextMap(text,encode(text));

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
