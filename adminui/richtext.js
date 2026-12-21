// go-shop admin: visual editor of the page text, with a switch to HTML and back.
// Loaded after admin.js and before catalog.js. No dependency.
//
// A text is only rewritten when the person changes it: until then the stored
// body (Markdown or HTML) is left as it is. What is written is HTML without
// blank lines, which Hugo leaves untouched in a .md page (needs
// markup.goldmark.renderer.unsafe) as well as in a .html page.
'use strict';

const RT = (() => {
  const BLOCK = new Set('address article aside blockquote center dd details dialog div dl dt fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hr li main menu nav ol p section summary table tbody td tfoot th thead tr ul pre'.split(' '));
  // Shown as a fixed box in the visual editor, written back as they were.
  const FIXED = new Set('script style iframe form fieldset input button select textarea video audio object embed svg canvas math noscript template link meta base title details dialog picture map'.split(' '));
  const VOID = new Set('area base br col embed hr img input link meta source track wbr'.split(' '));
  // Attributes the visual editor shows; the others are set aside in data-rt, so
  // that a text's ids, classes and styles do not mix with the admin's own.
  const LIVE = new Set('href title alt colspan rowspan start width height lang dir'.split(' '));
  const HTML_BLOCK = /^ {0,3}<(?:!--|\/?(?:address|article|aside|blockquote|center|dd|details|dialog|div|dl|dt|fieldset|figcaption|figure|footer|form|h[1-6]|header|hr|iframe|li|link|main|menu|nav|ol|p|section|summary|table|tbody|td|tfoot|th|thead|title|tr|ul)(?:[\s/>]|$))/i;
  const RAW_BLOCK = /^ {0,3}<(pre|script|style|textarea)(?:[\s>]|$)/i;

  /* ---------------- Markdown → HTML ---------------- */
  // The Markdown of product texts: paragraphs, headings, simple lists, quotes,
  // bold, italic, code, links, images and HTML. Returns null for anything else
  // (tables, code blocks, nested lists, shortcodes…): such a text is edited as source.
  function inline(s) {
    const held = [];
    const hold = (h) => '\u0000' + (held.push(h) - 1) + '\u0000';
    let bad = false;
    s = s.replace(/\\\n/g, () => hold('<br>'))
      .replace(/\\([!-/:-@[-`{-~])/g, (_, c) => hold(esc(c)))
      .replace(/(`+)([^`]|[^`][\s\S]*?[^`])\1(?!`)/g, (_, t, c) => hold('<code>' + esc(c.replace(/\n/g, ' ').replace(/^ (.*[^ ].*) $/, '$1')) + '</code>'))
      .replace(/<((?:https?:|mailto:)[^\s<>]+)>/g, (_, u) => hold(`<a href="${esc(u)}">${esc(u)}</a>`))
      .replace(/<!--[\s\S]*?-->|<\/?[a-zA-Z][^<>]*>/g, (t) => hold(t))
      .replace(/&(?:#\d+|#x[0-9a-f]+|[a-z][a-z0-9]*);/gi, (t) => hold(t));
    const dest = '\\(\\s*(<[^<>\\n]*>|[^\\s()<>]*(?:\\([^\\s()]*\\)[^\\s()]*)*)(?:\\s+"([^"]*)")?\\s*\\)';
    const url = (u) => esc(u.replace(/^<|>$/g, ''));
    s = s.replace(new RegExp('!\\[([^\\[\\]]*)\\]' + dest, 'g'), (_, a, u, t) => hold(`<img src="${url(u)}" alt="${esc(a)}"${t ? ` title="${esc(t)}"` : ''}>`))
      .replace(new RegExp('\\[([^\\[\\]]*)\\]' + dest, 'g'), (_, a, u, t) => hold(`<a href="${url(u)}"${t ? ` title="${esc(t)}"` : ''}>`) + (/https?:|www\.|@/.test(a) ? hold(esc(a)) : a) + hold('</a>'));
    s = s.replace(/(^|[\s*_~(])((?:https?:\/\/|www\.)[^\s<>*\u0000]*[^\s<>*\u0000?!.,:;"')\]])/g, (_, b, u) => b + hold(`<a href="${esc(/^www/.test(u) ? 'https://' + u : u)}">${esc(u)}</a>`))
      .replace(/(^|[\s*_~(])([\w.+-]+@[\w-]+(?:\.[\w-]*\w)+)/g, (_, b, u) => b + hold(`<a href="mailto:${u}">${u}</a>`));
    if (/\]\[|\[\^/.test(s)) bad = true; // reference links, footnotes
    s = s.replace(/[&<>"]/g, (c) => esc(c))
      .replace(/ {2,}\n/g, '<br>').replace(/\n/g, ' ')
      .replace(/\*\*\*(?=\S)([^*]*[^*\s])\*\*\*/g, '<strong><em>$1</em></strong>')
      .replace(/\*\*(?=\S)((?:[^*]|\*(?!\*))*[^\s*]\*?)\*\*/g, '<strong>$1</strong>')
      .replace(/\*(?=[^\s*])([^*]*[^\s*])\*|\*([^\s*])\*/g, (_, a, b) => `<em>${a || b}</em>`)
      .replace(/(^|[^\p{L}\p{N}_])__(?=\S)([^_]*[^_\s])__(?![\p{L}\p{N}_])/gu, '$1<strong>$2</strong>')
      .replace(/(^|[^\p{L}\p{N}_])_(?=\S)([^_]*[^_\s]|[^_\s])_(?![\p{L}\p{N}_])/gu, '$1<em>$2</em>')
      .replace(/~~(?=\S)([^~]*[^~\s])~~/g, '<del>$1</del>');
    for (let i = 0; i < 3 && s.includes('\u0000'); i++) s = s.replace(/\u0000(\d+)\u0000/g, (_, n) => held[+n]);
    return bad ? null : s;
  }

  function fromMarkdown(src) {
    if (/\{\{[<%]/.test(src)) return null;
    const lines = src.replace(/\r\n?/g, '\n').replace(/\t/g, '    ').split('\n');
    const out = [];
    let i = 0;
    const text = (s) => { const h = inline(s); if (h == null) throw new RangeError('markdown'); return h; };
    const blank = (l) => l == null || !l.trim();
    const item = /^ {0,3}([-*+]|\d{1,9}[.)])( +)(\S.*)$/;
    const rule = /^ {0,3}([-*_])(?: *\1){2,} *$/;
    try {
      while (i < lines.length) {
        const l = lines[i];
        if (blank(l)) { i++; continue; }
        if (/^ {4}/.test(l) || /^ {0,3}(```|~~~)/.test(l) || /^ {0,3}\[[^\]]+\]:/.test(l)) return null;
        let m = RAW_BLOCK.exec(l);
        if (m) {
          const end = new RegExp('</' + m[1] + '>', 'i'); const a = i;
          while (i < lines.length && !end.test(lines[i])) i++;
          out.push(lines.slice(a, ++i).join('\n')); continue;
        }
        if (HTML_BLOCK.test(l)) {
          const a = i;
          if (/^ *<!--/.test(l)) { while (i < lines.length && !lines[i].includes('-->')) i++; i++; } else while (i < lines.length && !blank(lines[i])) i++;
          out.push(lines.slice(a, i).join('\n')); continue;
        }
        if ((m = /^ {0,3}(#{1,6})(?: +(.*?))?(?: +#+)? *$/.exec(l))) {
          if (/\{[^}]*\}$/.test(m[2] || '')) return null;
          out.push(`<h${m[1].length}>${text(m[2] || '')}</h${m[1].length}>`); i++; continue;
        }
        if (rule.test(l)) { out.push('<hr>'); i++; continue; }
        if (/^ {0,3}>/.test(l)) {
          const q = [];
          while (i < lines.length && /^ {0,3}>/.test(lines[i])) q.push(lines[i++].replace(/^ {0,3}> ?/, ''));
          if (!blank(lines[i])) return null;
          const h = fromMarkdown(q.join('\n')); if (h == null) return null;
          out.push(`<blockquote>${h}</blockquote>`); continue;
        }
        if ((m = item.exec(l))) {
          const kind = m[1].slice(-1); const start = parseInt(m[1], 10); const items = []; let loose = false;
          while (i < lines.length) {
            const n = item.exec(lines[i]);
            if (n && n[1].slice(-1) === kind && !rule.test(lines[i])) {
              if (item.test(n[3]) || /^(#|>|```|~~~|\[[ xX]\] )/.test(n[3]) || n[2].length > 4) return null;
              items.push(n[3]); i++; continue;
            }
            if (blank(lines[i])) {
              let j = i; while (j < lines.length && blank(lines[j])) j++;
              const next = item.exec(lines[j] || '');
              if (next && next[1].slice(-1) === kind && !rule.test(lines[j])) { loose = true; i = j; continue; }
              if (/^ /.test(lines[j] || '')) return null;
              break;
            }
            if (n || /^ *([-*+]|\d+[.)]) /.test(lines[i]) || /^ {0,3}(#|>|<|```|~~~)/.test(lines[i])) return null;
            items[items.length - 1] += '\n' + lines[i++].trimStart();
          }
          const tag = isNaN(start) ? 'ul' : 'ol';
          out.push(`<${tag}${start > 1 || start === 0 ? ` start="${start}"` : ''}>${items.map((t) => { const h = text(t.trimEnd()); return `<li>${loose ? `<p>${h}</p>` : h}</li>`; }).join('')}</${tag}>`);
          continue;
        }
        const p = [];
        while (i < lines.length && !blank(lines[i])) {
          if (p.length) {
            if (/^ {0,3}(=+|-+) *$/.test(lines[i])) return null; // underlined heading
            if (/^ {0,3}(#{1,6}( |$)|>|```|~~~)/.test(lines[i]) || HTML_BLOCK.test(lines[i]) || RAW_BLOCK.test(lines[i]) || rule.test(lines[i]) || /^ {0,3}([-*+]|1[.)]) +\S/.test(lines[i])) break;
            if (/^[ |:-]*-[ |:-]*$/.test(lines[i])) return null; // table
          }
          p.push(lines[i++].trimStart());
        }
        out.push(`<p>${text(p.join('\n').trimEnd())}</p>`);
      }
    } catch (e) { if (e instanceof RangeError) return null; throw e; }
    return out.join('\n');
  }

  /* ---------------- HTML → editable nodes ---------------- */
  const tagOf = (n) => (n.nodeType === 1 ? n.localName : '');
  const isBlock = (n) => n.nodeType === 1 && (BLOCK.has(n.localName) || (n.dataset.rtFixed != null && n.dataset.rtInline == null));

  function load(html) {
    const doc = new DOMParser().parseFromString('<!doctype html><body>' + html, 'text/html'); // inert
    // Tags the parser moves to <head> only when they come first.
    if (doc.head.childNodes.length) doc.body.prepend(...doc.head.childNodes);
    const walk = (node) => {
      for (const n of [...node.childNodes]) {
        if (n.nodeType === 3) {
          // The editor shows every space (pre-wrap): drop those that a page does not show.
          if (n.parentElement.closest('pre')) continue;
          const edge = (x) => (x ? x.nodeType === 1 && BLOCK.has(x.localName) : BLOCK.has(n.parentElement.localName) || n.parentElement === doc.body);
          let s = n.data.replace(/[ \t\r\n\f]+/g, ' ');
          if (edge(n.previousSibling)) s = s.replace(/^ /, '');
          if (edge(n.nextSibling)) s = s.replace(/ $/, '');
          if (s) n.data = s; else n.remove();
          continue;
        }
        if (n.nodeType !== 1) continue;
        const t = n.localName;
        if (FIXED.has(t)) {
          const box = doc.createElement('span');
          box.dataset.rtFixed = n.outerHTML; box.contentEditable = 'false'; box.className = 'rt-fixed'; box.textContent = `<${t}>`;
          if (n.parentElement.closest('p,li,h1,h2,h3,h4,h5,h6,td,th,a')) box.dataset.rtInline = '';
          n.replaceWith(box); continue;
        }
        const aside = [];
        for (const a of [...n.attributes]) {
          if (LIVE.has(a.name)) continue;
          aside.push([a.name, a.value]); n.removeAttributeNode(a);
          if (t === 'img' && a.name === 'src') n.setAttribute('src', imgSrc(a.value));
        }
        if (aside.length) n.dataset.rt = JSON.stringify(aside);
        walk(n);
      }
    };
    walk(doc.body);
    const f = document.createDocumentFragment();
    f.append(...[...doc.body.childNodes].map((n) => document.adoptNode(n)));
    return f;
  }

  /* ---------------- editable nodes → HTML ---------------- */
  // Hugo reads {{ in a page as a shortcode: in a text it is written as entities.
  const escText = (s) => esc(s).replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/\u00a0/g, '&nbsp;').replace(/\{\{/g, '&#123;&#123;');
  const RENAME = { b: 'strong', i: 'em', strike: 's' };
  const noBlank = (h) => h.replace(/\n(?:[ \t\r]*\n)+/g, '\n');

  function attrs(n) {
    const own = n.dataset.rt ? JSON.parse(n.dataset.rt) : [];
    const names = new Set(own.map((a) => a[0]));
    for (const a of n.attributes) if (LIVE.has(a.name) && !names.has(a.name)) own.push([a.name, a.value]);
    return own.map(([k, v]) => ` ${k}="${esc(v).replace(/&#39;/g, "'").replace(/\{\{/g, '&#123;&#123;').replace(/\s*\n\s*/g, ' ')}"`).join('');
  }
  function inlineHTML(n, pre) {
    if (n.nodeType === 3) return pre ? escText(n.data).replace(/\n(?=\n)/g, '&#10;') : escText(n.data.replace(/[ \t\r\n\f\u200b]+/g, ' '));
    if (n.nodeType === 8) return `<!--${noBlank(n.data)}-->`;
    if (n.nodeType !== 1) return '';
    if (n.dataset.rtFixed != null) return noBlank(n.dataset.rtFixed);
    const t = RENAME[n.localName] || n.localName;
    if (VOID.has(t)) return `<${t}${attrs(n)}>`;
    const inner = [...n.childNodes].map((c) => inlineHTML(c, pre || t === 'pre')).join('');
    const a = attrs(n);
    if ((t === 'span' || t === 'font') && !a) return inner; // left by the browser when joining lines
    if (!inner && !a && !BLOCK.has(t)) return '';
    return `<${t}${a}>${inner}</${t}>`;
  }
  const trimBr = (h) => h.replace(/^ +| +$/g, '').replace(/ *<br> *$/, '').replace(/ *<br> */g, '<br>');

  // One block a line; loose text becomes paragraphs (not inside a div and the like).
  function blockLines(node, loose = true, top = false) {
    const out = []; let run = [];
    const flush = () => {
      if (!run.length) return;
      const h = trimBr(run.map((n) => inlineHTML(n)).join('')); const only = run.every((n) => n.nodeType === 8 || (n.nodeType === 3 && !n.data.trim()));
      run = [];
      if (!h) return;
      out.push(only || !loose ? h : `<p>${h}</p>`);
    };
    for (const n of node.childNodes) {
      if (!isBlock(n)) { run.push(n); continue; }
      flush();
      if (n.dataset.rtFixed != null) {
        const h = noBlank(n.dataset.rtFixed);
        if (!top || HTML_BLOCK.test(h) || RAW_BLOCK.test(h)) out.push(h); else out.push('<div>', h, '</div>');
        continue;
      }
      const t = n.localName; const a = attrs(n);
      const nested = [...n.children].some(isBlock);
      if (t === 'hr') out.push(`<hr${a}>`);
      else if (t === 'pre') out.push(inlineHTML(n));
      else if (/^(ul|ol|menu|dl|table|thead|tbody|tfoot|tr)$/.test(t)) out.push(`<${t}${a}>`, ...rows(n), `</${t}>`);
      else if ((t === 'p' || (t === 'div' && !a)) && !nested) out.push(`<p${a}>${trimBr(inlineHTML0(n)) || '&nbsp;'}</p>`);
      else if (/^(p|h[1-6])$/.test(t)) out.push(...blockLines(n)); // a list the browser made inside a paragraph or heading
      else if (nested || /^(blockquote|div|section|article|figure|header|footer|main|aside|nav|center|address)$/.test(t)) out.push(`<${t}${a}>`, ...(nested || t === 'blockquote' ? blockLines(n, t === 'blockquote') : [trimBr(inlineHTML0(n))].filter(Boolean)), `</${t}>`);
      else { const h = trimBr(inlineHTML0(n)); if (h || a) out.push(`<${t}${a}>${h}</${t}>`); }
    }
    flush();
    return out;
  }
  const inlineHTML0 = (n) => [...n.childNodes].map((c) => inlineHTML(c)).join('');
  function rows(n) {
    const out = [];
    for (const c of n.childNodes) {
      if (c.nodeType !== 1) { if (c.nodeType === 8) out.push(inlineHTML(c)); else if (c.data.trim()) out.push(tagOf(n) === 'ul' || tagOf(n) === 'ol' ? `<li>${escText(c.data.trim())}</li>` : escText(c.data.trim())); continue; }
      if (!/^(li|dt|dd|td|th|caption)$/.test(c.localName)) { out.push(...blockLines({ childNodes: [c] })); continue; }
      const kids = [...c.children].some(isBlock);
      if (!kids) { out.push(`<${c.localName}${attrs(c)}>${trimBr(inlineHTML0(c))}</${c.localName}>`); continue; }
      // Text followed by a nested list stays text.
      const parts = []; let run = '';
      for (const k of c.childNodes) if (isBlock(k)) { if (trimBr(run)) parts.push(trimBr(run)); run = ''; parts.push(...blockLines({ childNodes: [k] })); } else run += inlineHTML(k);
      if (trimBr(run)) parts.push(trimBr(run));
      out.push(`<${c.localName}${attrs(c)}>${parts.join('\n')}</${c.localName}>`);
    }
    return out;
  }
  function save(root) {
    const l = blockLines(root, true, true);
    const empty = (x) => /^<(p|h[1-6])>(&nbsp;| )*<\/\1>$/.test(x);
    while (l.length && empty(l[0])) l.shift();
    while (l.length && empty(l[l.length - 1])) l.pop();
    return l.length ? noBlank(l.join('\n')) + '\n' : '';
  }
  const clean = (html) => save(load(html));

  // What another page or Word puts on the clipboard, down to plain formatting.
  const PASTE = new Set('p h2 h3 h4 ul ol li strong em u s sub sup a br blockquote hr table thead tbody tr td th'.split(' '));
  function pasted(html) {
    const doc = new DOMParser().parseFromString(html, 'text/html');
    doc.querySelectorAll('script,style,head,meta,link,title,template,noscript,iframe,object,svg').forEach((n) => n.remove());
    const walk = (node) => {
      for (const n of [...node.childNodes]) {
        if (n.nodeType === 8) { n.remove(); continue; }
        if (n.nodeType !== 1) continue;
        walk(n);
        let t = RENAME[n.localName] || n.localName;
        if (t === 'h1') t = 'h2'; else if (/^h[56]$/.test(t)) t = 'h4';
        const st = n.getAttribute('style') || ''; // n.style is empty under the admin's CSP
        if (t === 'span' && /font-weight:\s*(bold|[6-9]00)/i.test(st)) t = 'strong'; else if (t === 'span' && /font-style:\s*italic/i.test(st)) t = 'em';
        if (t === 'strong' && /font-weight:\s*(normal|400)/i.test(st)) t = ''; // Google Docs wrapper
        if (t === 'div' && ![...n.children].some(isBlock)) t = 'p';
        if (!PASTE.has(t)) { n.replaceWith(...n.childNodes); continue; }
        const e = doc.createElement(t);
        const href = n.getAttribute('href');
        if (t === 'a') { if (!/^(https?:|mailto:|tel:|\/|#)/i.test(href || '')) { n.replaceWith(...n.childNodes); continue; } e.setAttribute('href', href); }
        for (const k of ['colspan', 'rowspan']) if (n.hasAttribute(k)) e.setAttribute(k, n.getAttribute(k));
        e.append(...n.childNodes); n.replaceWith(e);
      }
    };
    walk(doc.body);
    const inlineOnly = ![...doc.body.children].some(isBlock);
    return inlineOnly ? inlineHTML0(doc.body) : save(load(doc.body.innerHTML));
  }

  /* ---------------- the editor ---------------- */
  const TOOLS = [['bold', '<b>B</b>', 'Bold'], ['italic', '<i>I</i>', 'Italic'], ['underline', '<u>U</u>', 'Underline'], null,
    ['insertUnorderedList', '• List', 'Bulleted list'], ['insertOrderedList', '1. List', 'Numbered list'], null,
    ['link', 'Link', 'Add or change a link'], ['image', 'Image', 'Insert an image'], ['insertHorizontalRule', 'Line', 'Separator line'], null,
    ['clear', 'Clear', 'Remove the formatting'], ['undo', '↶', 'Undo'], ['redo', '↷', 'Redo']];
  let asHTML = false; // the chosen view, kept from one language to the next

  // mount shows body in host; onchange receives the new HTML when it is edited.
  function mount(host, body, { path = '', lang = '', onchange, upload }) {
    const html = /\.html?$/i.test(path) ? (/\{\{[<%]/.test(body) ? null : body) : fromMarkdown(body);
    if (html == null) {
      host.innerHTML = `<div class="rt-head"><span>Page text</span></div><p class="muted">This text has special code that the visual editor cannot show, so you see its source.</p><textarea rows="12" class="code" aria-label="Page text">${esc(body)}</textarea>`;
      $('textarea', host).addEventListener('input', (e) => onchange(e.target.value));
      return;
    }
    let cur = html;
    const spell = lang ? ` lang="${esc(lang)}"` : ''; // spelling is checked in the text's language
    host.innerHTML = `<div class="rt-head"><span>Page text</span><div class="rt-switch" role="group" aria-label="View"><button type="button" data-rtview="visual">Visual</button><button type="button" data-rtview="html">HTML</button></div></div>
      <div class="rt-box"><div class="rt-bar" role="toolbar" aria-label="Formatting"><select aria-label="Text style"><option value="p">Text</option><option value="h2">Heading</option><option value="h3">Subheading</option><option value="blockquote">Quote</option></select>${TOOLS.map((t) => (t ? `<button type="button" data-rtcmd="${t[0]}" title="${t[2]}" aria-label="${t[2]}">${t[1]}</button>` : '<span class="rt-sep"></span>')).join('')}</div>
      <div class="rt-area" contenteditable="true" role="textbox" aria-multiline="true" aria-label="Page text"${spell}></div>
      <textarea class="code rt-code" rows="16" spellcheck="false" aria-label="Page text in HTML" hidden></textarea></div>`;
    const area = $('.rt-area', host); const code = $('.rt-code', host); const bar = $('.rt-bar', host); const style = $('select', bar);
    const show = () => {
      if (asHTML) code.value = clean(cur); else { area.replaceChildren(load(cur)); if (!area.childNodes.length) area.innerHTML = '<p><br></p>'; }
      code.hidden = !asHTML; area.hidden = bar.hidden = asHTML;
      $$('[data-rtview]', host).forEach((b) => { const on = (b.dataset.rtview === 'html') === asHTML; b.classList.toggle('on', on); b.setAttribute('aria-pressed', on); });
    };
    const edited = () => { cur = save(area); onchange(cur); };
    const exec = (c, v) => { document.execCommand('styleWithCSS', false, false); document.execCommand('defaultParagraphSeparator', false, 'p'); document.execCommand(c, false, v); };
    // The selection, put back after a dialog took the focus.
    let range = null;
    const remember = () => { const s = getSelection(); if (s.rangeCount && area.contains(s.anchorNode)) range = s.getRangeAt(0).cloneRange(); return range; };
    const back = (r = range) => { range = r; area.focus(); const s = getSelection(); s.removeAllRanges(); if (!range || !area.contains(range.startContainer)) { range = document.createRange(); range.selectNodeContents(area); range.collapse(false); } s.addRange(range); };
    const up = (sel) => { const n = getSelection().anchorNode; const e = n && (n.nodeType === 1 ? n : n.parentElement); const x = e && e.closest(sel); return x && x !== area && area.contains(x) ? x : null; };
    const state = () => {
      if (!area.isConnected) { document.removeEventListener('selectionchange', state); return; }
      if (!area.contains(getSelection().anchorNode)) return;
      remember();
      const b = up('h1,h2,h3,h4,h5,h6,blockquote,p,li'); const t = up('blockquote') ? 'blockquote' : tagOf(b || area);
      style.value = t === 'h1' ? 'h2' : /^h[3-6]$/.test(t) ? 'h3' : t === 'h2' || t === 'blockquote' ? t : 'p';
      for (const c of ['bold', 'italic', 'underline', 'insertUnorderedList', 'insertOrderedList']) { let on = false; try { on = document.queryCommandState(c); } catch { /* not supported */ } $(`[data-rtcmd="${c}"]`, bar).classList.toggle('on', on); }
      $('[data-rtcmd=link]', bar).classList.toggle('on', !!up('a'));
    };
    document.addEventListener('selectionchange', state);
    area.addEventListener('focus', () => exec('defaultParagraphSeparator', 'p'));

    const setStyle = (t) => {
      if (t === 'blockquote' && up('li')) return; // the browser would only indent the list
      const q = up('blockquote');
      if (q && t !== 'blockquote') exec('outdent');
      if (t === 'blockquote') { if (!q) { exec('formatBlock', '<p>'); exec('indent'); $$('blockquote[style]', area).forEach((x) => x.removeAttribute('style')); } } else exec('formatBlock', `<${t}>`);
    };
    const link = async () => {
      const at = remember(); const a = up('a'); const none = !a && (!at || at.collapsed);
      const f = await dialog('Link', `<label>Address <input name="u" value="${esc(a ? a.getAttribute('href') : '')}" placeholder="https://… or /page/"></label>${none ? '<label>Text <input name="t"></label>' : ''}${a ? '<p class="muted">Empty the address to remove the link.</p>' : ''}`, 'OK');
      if (!f) return;
      let u = f.get('u').trim();
      if (/^[^\s@/:]+@[^\s@/]+\.[^\s@/]+$/.test(u)) u = 'mailto:' + u; else if (/^(www\.|[a-z0-9-]+(\.[a-z0-9-]+)+(\/|$))/i.test(u)) u = 'https://' + u;
      if (u && !/^(https?:|mailto:|tel:|\/|#)/i.test(u)) throw new Error('Use a web address (https://…), an email address or a page of the site (/page/).');
      back(at);
      if (a) { if (u) a.setAttribute('href', u); else a.replaceWith(...a.childNodes); } else if (u && none) exec('insertHTML', `<a href="${esc(u)}">${esc(f.get('t').trim() || u)}</a>`); else if (u) exec('createLink', u);
      edited();
    };
    const putImages = (list, alt, at) => {
      back(at);
      exec('insertHTML', list.map((u) => `<img src="${esc(imgSrc(u))}" alt="${esc(alt || '')}" data-rt="${esc(JSON.stringify([['src', u]]))}">`).join(''));
      edited();
    };
    const image = async () => {
      const at = remember();
      const media = await api('/site/media');
      const f = await dialog('Insert an image', `<label>From this device <input type="file" name="file" accept="image/*"></label>${media.length ? `<div class="lib">${media.map((m) => `<label><input type="radio" name="u" value="${esc(m.url)}"><img src="${esc(imgSrc(m.url))}" alt="" loading="lazy"></label>`).join('')}</div>` : ''}<label>Description <small>(for people who cannot see the image)</small><input name="alt"></label>`, 'Insert');
      if (!f) return;
      const file = f.get('file');
      if (file && file.size) putImages(await upload([file]), f.get('alt').trim(), at); else if (f.get('u')) putImages([f.get('u')], f.get('alt').trim(), at);
    };

    bar.addEventListener('mousedown', (e) => { if (e.target.closest('button')) e.preventDefault(); }); // keeps the selection
    style.addEventListener('input', (e) => e.stopPropagation());
    style.addEventListener('change', () => { back(); setStyle(style.value); edited(); state(); });
    bar.addEventListener('click', run(async (e) => {
      const b = e.target.closest('[data-rtcmd]'); if (!b) return;
      const c = b.dataset.rtcmd;
      if (c === 'link') return link();
      if (c === 'image') return image();
      if (!area.contains(getSelection().anchorNode)) back();
      if (c === 'clear') { exec('removeFormat'); exec('unlink'); setStyle('p'); } else exec(c);
      edited(); state();
    }));
    area.addEventListener('input', edited);
    area.addEventListener('keydown', run(async (e) => { if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); await link(); } }));
    area.addEventListener('click', (e) => { if (e.target.closest('a')) e.preventDefault(); });
    area.addEventListener('drop', (e) => { if (e.dataTransfer.files.length || !e.dataTransfer.types.includes('text/plain')) e.preventDefault(); });
    area.addEventListener('paste', run(async (e) => {
      e.preventDefault();
      const d = e.clipboardData; const h = d.getData('text/html'); const t = d.getData('text/plain');
      const files = [...d.files].filter((x) => x.type.startsWith('image/'));
      if (files.length && !t) { const at = remember(); putImages(await upload(files), '', at); return; }
      if (h) exec('insertHTML', pasted(h));
      else if (/\n/.test(t.trim())) exec('insertHTML', t.trim().split(/\r?\n(?:[ \t]*\r?\n)+/).map((p) => `<p>${esc(p).replace(/\r?\n/g, '<br>')}</p>`).join(''));
      else exec('insertText', t);
      edited();
    }));
    code.addEventListener('input', () => { cur = clean(code.value); onchange(cur); });
    $('.rt-switch', host).addEventListener('click', (e) => { const b = e.target.closest('[data-rtview]'); if (b) { asHTML = b.dataset.rtview === 'html'; range = null; show(); } });
    show();
  }
  return { mount, fromMarkdown, clean, pasted };
})();
