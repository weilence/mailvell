(adaptColors, nativeFrameLinks) => {
  "use strict";
  const host = document.getElementById("conversation");
  if (!host) return false;
  if (window.renderConversation) return true;
  let root = node("div","page");
  host.append(root);
  const cards = new Map();
  let focus = 0, target = null, locked = false, resume = null;

  function node(tag, cls, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    return el;
  }
  function button(text, click, cls) {
    const el = node("button", cls, text);
    el.onclick = click;
    return el;
  }
  function send(id, action, n = 0) {
    if (!locked) console.log("mailvell:" + id + ":" + action + ":" + n);
  }

  // Keep at most one painted page and one incoming page. Both remain
  // connected: reparenting an iframe would navigate it a second time.
  let previous = null, deadline, announce = 0;
  function presented() {
    if (!previous && announce) {
      console.log("mailvell:shown:" + announce);
      announce = 0;
    }
  }
  function stage() {
    for (const c of cards.values()) dispose(c);
    cards.clear();
    target = reading = null;
    if (previous) root.remove();
    else {
      previous = root;
      previous.inert = true;
      // Bound how long old content can stay visible on a network miss.
      // Rapid selections share the deadline, never prolonging it.
      deadline = setTimeout(commit, 200);
    }
    root = node("div","page staging");
    root.inert = true;
    host.append(root);
  }
  function position() {
    if (previous) return;
    const saved = cards.get(resume?.ID);
    if (saved) {
      const y = scrollY + saved.el.getBoundingClientRect().top + resume.Offset;
      window.scrollTo(0, y);
    } else if (cards.size === 1) window.scrollTo(0,0);
    else target?.scrollIntoView({block:"start"});
    lastScroll = scrollY;
  }
  function commit() {
    if (!previous) return;
    clearTimeout(deadline);
    previous.remove();
    previous = null;
    root.classList.remove("staging");
    root.inert = false;
    position();
    presented();
  }
  function commitIfReady() {
    if (!previous) return;
    const card = cards.get(selected);
    if (!card || card.content.hidden || card.body.querySelector(":scope > button:only-child, :scope > .plain") ||
        card.body.querySelector("iframe.main")?.style.visibility === "visible") commit();
  }

  // Follow explicit navigation only until the reader takes control. Preserve
  // the top visible card across subsequent changes to earlier messages.
  let lastScroll = null, didScroll = false;
  function release() {
    if (previous) return;
    target?.classList.remove("waiting");
    target = resume = null;
    lastScroll = scrollY;
  }
  for (const event of ["wheel","pointerdown","touchstart","keydown"]) {
    window.addEventListener(event, release, { capture:true, passive:true });
  }
  function anchor() {
    if (previous) return () => {};
    if (target || resume) return position;
    for (const el of root.children) {
      const rect = el.getBoundingClientRect();
      if (rect.bottom > 0) return () => {
        if (el.isConnected) {
          window.scrollBy(0, el.getBoundingClientRect().top - rect.top);
          lastScroll = scrollY;
        }
      };
    }
    return () => {};
  }

  // Check the body itself, including cards swept past between scroll events.
  // Restoring focus and preloading bodies alone never start a reading pass.
  function readThrough(delta) {
    if (!didScroll || locked || target || previous || resume || cards.size < 2) return;
    for (const c of cards.values()) {
      if (c.id === selected || c.content.hidden || c.pending || c.reported ||
          !c.el.classList.contains("unread")) continue;
      const frame = c.body.querySelector("iframe.main");
      if (frame && frame.style.visibility !== "visible") continue;
      const body = frame || c.body.querySelector(":scope > .plain");
      if (!body) continue;
      const r = body.getBoundingClientRect();
      const visible = Math.min(r.bottom,innerHeight) - Math.max(r.top,0);
      const crossed = delta > 0 ? r.bottom <= 0 && r.bottom + delta > 0 :
                      r.top >= innerHeight && r.top + delta < innerHeight;
      if (r.height > 0 && (visible >= Math.min(24,r.height) || crossed)) {
        c.reported = true;
        send(c.id,"viewed",focus);
      }
    }
  }

  // A card anchor cannot see reflow *inside* a message. Capture a visible
  // paragraph while scrolling, before the next image changes its offset.
  let reading = null;
  window.addEventListener("scroll", () => {
    reading = null;
    if (previous) return;
    // A scrollbar drag need not dispatch a pointer event to the page.
    // Explicit positioning and layout compensation record their own offsets.
    if (lastScroll !== null && scrollY !== lastScroll) {
      const delta = scrollY - lastScroll;
      release();
      didScroll = true;
      readThrough(delta);
    }
    if (target || resume) return;
    // Only a temporary card id and its pixel offset cross the bridge.
    for (const el of root.children) {
      const rect = el.getBoundingClientRect();
      if (rect.bottom <= 0) continue;
      send(el.dataset.card, "position", Math.max(0, Math.round(-rect.top)));
      break;
    }
    const x = Math.floor(innerWidth / 2), y = 24;
    const frame = document.elementFromPoint(x,y);
    if (frame?.tagName !== "IFRAME") return;
    const rect = frame.getBoundingClientRect();
    const doc = frame.contentDocument;
    const el = doc?.elementFromPoint(x-rect.left, y-rect.top);
    if (!el || el === doc.body || el === doc.documentElement) return;
    reading = {frame, el, top:el.getBoundingClientRect().top};
  }, {passive:true});

  function bindLink(card, link, localIndex, native = false) {
    const index = localIndex + (card.offset || 0);
    link.setAttribute("href","https://mailvell-preview.invalid/link/"+index+"#"+card.id);
    // WebKit suppresses click handlers inside script-disabled frames.
    // The host cancels the top-level request and resolves the placeholder.
    if (native) {
      link.target = "_top";
      return;
    }
    link.addEventListener("click", e => {
      e.preventDefault();
      if (e.isTrusted) send(card.id,"link",index);
    });
  }

  function frameBody(card, source, previousHeight) {
    const frame = node("iframe", card.nested ? "nested" : "main");
    frame.title = "邮件正文";
    if (previousHeight) frame.style.height = previousHeight + "px";
    // Same-origin access is for the parent observer only. Never add
    // allow-scripts. No sender node or stylesheet enters the outer document.
    frame.setAttribute("sandbox", nativeFrameLinks
      ? "allow-same-origin allow-top-navigation-by-user-activation"
      : "allow-same-origin");
    frame.referrerPolicy = "no-referrer";
    frame.srcdoc = source;
    const slot = node("div");
    slot.style.minHeight = previousHeight ? previousHeight+"px" : "5rem";
    slot.append(frame);
    let observer, pendingFrame, imageTimer, disposed = false;
    const timeout = setTimeout(() => {
      cancelAnimationFrame(pendingFrame);
      send(card.id,"plain");
    }, 8000);

    // A local document usually fires load immediately. Remote images can
    // hold it open, so also listen for the parser in the new srcdoc document.
    function attach() {
      if (disposed || !frame.isConnected || observer) return;
      const doc = frame.contentDocument;
      if (!doc || doc.URL !== "about:srcdoc") {
        // The initial about:blank has no event for srcdoc navigation.
        cancelAnimationFrame(pendingFrame);
        pendingFrame = requestAnimationFrame(attach);
        return;
      }
      if (doc.readyState === "loading") {
        doc.addEventListener("DOMContentLoaded", attach, {once:true});
        return;
      }
      if (!doc.body) return;
      clearTimeout(committed);
      clearTimeout(background);
      clearTimeout(timeout);
      cancelAnimationFrame(pendingFrame);
      doc.documentElement.style.setProperty("overflow-y","hidden","important");
      doc.documentElement.style.setProperty("overflow-x","auto","important");
      card.scale = () => {
        doc.documentElement.style.fontSize = (16 * parseFloat(document.documentElement.style.fontSize) / 14)+"px";
      };
      card.scale();
      if (document.documentElement.classList.contains("dark")) {
        // Unsupported sender styles must not prevent first layout.
        try { card.colors = adaptColors(doc, card.original); }
        catch { card.colors = null; }
        card.palette.hidden = !card.colors;
      }
      let changedAt = 0, burst = 0;
      const measure = () => {
        if (disposed || !frame.isConnected) return;
        const body = doc.body;
        const h = Math.ceil(Math.max(body.getBoundingClientRect().bottom, body.scrollHeight, 1));
        if (frame.height === String(h)) return;
        // Guard against sender CSS that uses a multiple of the iframe's
        // viewport height and would otherwise resize itself forever.
        const now = performance.now();
        burst = now-changedAt < 80 ? burst+1 : 0;
        changedAt = now;
        if (burst > 20 || h > 1000000) {
          observer.disconnect();
          send(card.id,"plain");
          return;
        }
        const restore = anchor();
        frame.height = String(h);
        frame.style.height = h + "px";
        slot.style.minHeight = "";
        frame.style.visibility = "visible";
        if (didScroll && !card.reported) requestAnimationFrame(() => readThrough(0));
        card.el.classList.remove("waiting");
        restore();
        if (card.id === selected) commitIfReady();
        if (!target && reading?.frame === frame && reading.el.isConnected) {
          const top = reading.el.getBoundingClientRect().top;
          window.scrollBy(0, top-reading.top);
          lastScroll = scrollY;
          reading.top = top;
        }
      };
      observer = new ResizeObserver(measure);
      observer.observe(doc.body);
      doc.addEventListener("load", measure, true);
      doc.addEventListener("toggle", measure, true);
      for (const event of ["wheel","pointerdown","touchstart","keydown"]) {
        doc.addEventListener(event, release, {capture:true, passive:true});
      }
      doc.addEventListener("pointerdown", e => {
        if (!e.target.closest("a[href],area[href]")) send(card.id,"select");
      }, true);
      for (const link of doc.querySelectorAll("a[href],area[href]")) {
        const match = /^https:\/\/mailvell-preview\.invalid\/link\/(\d+)$/.exec(link.getAttribute("href"));
        if (match) bindLink(card,link,Number(match[1]),nativeFrameLinks);
      }
      measure();

      // Restore resource attributes after initial layout, in a separate task.
      // Go still waits for the conversation to be shown before serving resources.
      const images = doc.querySelectorAll("link[data-mailvell-href],img[data-mailvell-src], img[data-mailvell-srcset], source[data-mailvell-srcset], [data-mailvell-background]");
      if (!images.length) return;
      imageTimer = setTimeout(() => {
        if (disposed || !frame.isConnected || frame.contentDocument !== doc) return;
        for (const el of images) {
          for (const attr of ["srcset", "src", "background", "href"]) {
            const key = "data-mailvell-" + attr;
            if (!el.hasAttribute(key)) continue;
            el.setAttribute(attr, el.getAttribute(key));
            el.removeAttribute(key);
          }
        }
      }, 0);
    }
    frame.addEventListener("load", attach);
    // A hidden native window may suspend animation frames. Also check
    // once after navigation has had a chance to commit the new document.
    const committed = setTimeout(attach, 0);
    const background = setTimeout(attach, 50);
    card.cleanup = () => {
      disposed = true;
      if (reading?.frame === frame) reading = null;
      frame.removeEventListener("load", attach);
      clearTimeout(committed);
      clearTimeout(background);
      clearTimeout(timeout);
      cancelAnimationFrame(pendingFrame);
      clearTimeout(imageTimer);
      observer?.disconnect();
      card.palette.hidden = true;
      card.colors = card.scale = card.cleanup = null;
    };
    return slot;
  }

  function plainBody(card, blocks) {
    const plain = node("div","plain");
    let quote;
    for (const block of blocks || []) {
      const line = node("div");
      if (block.Depth) {
        if (!quote) {
          quote = node("details");
          const summary = node("summary",null,"引用原文");
          quote.ontoggle = e => { summary.textContent = e.target.open ? "收起引用" : "引用原文"; };
          quote.append(summary);
          plain.append(quote);
        }
        line.className = "quote";
        line.style.marginLeft = (block.Depth - 1) * 10 + "px";
        quote.append(line);
      } else {
        quote = null;
        plain.append(line);
      }
      for (const run of block.Runs || []) {
        if (!run.Link) { line.append(run.Text); continue; }
        const link = node("a",null,run.Text);
        bindLink(card,link,run.Link-1);
        line.append(link);
      }
    }
    return plain;
  }

  function dispose(card) {
    card.body?.querySelector(".tracker-dialog[open]")?.close();
    card.cleanup?.();
    for (const child of card.children) child.cleanup?.();
    card.children.clear();
  }

  function attachedMessage(card, file, autoOpen) {
    const msg = file.Message, data = msg.Body;
    const box = node("section","attached");
    const bar = node("div","row");
    const toggle = button("",null,"cut");
    const save = button("另存为 .eml", () => send(card.id,"save",file.Index));
    save.title = file.Name+" · "+file.Size;
    toggle.title = msg.Subject;
    bar.append(toggle,save);
    const meta = node("div","metadata");
    for (const [label,value] of [["发件人",msg.From],["收件人",msg.To],["时间",msg.Date]]) {
      if (value) meta.append(node("div",null,label+"  "+value));
    }
    const content = node("div","letter");
    box.append(bar,meta,content);
    function show(open) {
      card.expanded.set(file.Index,open);
      toggle.setAttribute("aria-expanded",String(open));
      toggle.textContent = (open ? "▾ " : "▸ ")+"邮件附件 · "+msg.Subject;
      content.hidden = !open;
      if (!open) {
        card.children.get(file.Index)?.cleanup?.();
        card.children.delete(file.Index);
        content.replaceChildren();
        return;
      }
      const child = {id:card.id, nested:true, offset:msg.LinkOffset, el:box, palette:button("查看原始配色")};
      card.children.set(file.Index,child);
      child.palette.hidden = true;
      child.palette.onclick = () => {
        child.original = !child.original;
        child.colors?.(child.original);
        child.palette.textContent = child.original ? "使用深色配色" : "查看原始配色";
      };
      if (data.Notice) content.append(node("div","notice",data.Notice));
      content.append(child.palette, data.HTML ? frameBody(child,data.HTML) : plainBody(child,data.Plain));
    }
    toggle.onclick = () => show(content.hidden);
    show(card.expanded.get(file.Index) ?? autoOpen);
    return box;
  }

  function attachments(card, data) {
    const files = data.Files;
    if (!files?.length) return;
    const section = node("section","attachments");
    section.setAttribute("aria-label","附件");
    const list = node("div","files"), bar = node("div","filebar");
    const summary = files.length+" 个附件 · "+data.Total;
    const toggle = button("", () => show(list.hidden));
    const jump = button(summary, () => {
      show(true);
      toggle.focus({preventScroll:true});
      section.scrollIntoView({block:"nearest"});
    },"file-jump");
    function show(open) {
      card.filesOpen = open;
      list.hidden = !open;
      toggle.textContent = (open ? "▾ " : "▸ ")+summary;
      toggle.setAttribute("aria-expanded",String(open));
      if (!open) select(false);
    }
    bar.append(toggle);
    const picks = [], tools = node("div","row");
    const start = button("选择",()=>select(true));
    const all = button("全选",()=>{
      for (const box of picks) box.checked = true;
      count();
    });
    const save = button("",()=>{
      const indices = picks.filter(box=>box.checked).map(box=>box.value);
      if (indices.length) send(card.id,"save-selected",indices.join(","));
    });
    const more = node("details","file-more");
    const zip = button("打包保存为 ZIP",()=>{
      const items = tools.hidden ? picks : picks.filter(box=>box.checked);
      more.open = false;
      if (items.length > 1) send(card.id,"zip-selected",items.map(box=>box.value).join(","));
    });
    more.append(node("summary",null,"更多"),zip);
    function count() {
      const n = picks.filter(box=>box.checked).length;
      save.textContent = "保存所选 ("+n+")";
      save.hidden = n===0;
      more.open = false;
      more.hidden = !tools.hidden && n<2;
      zip.title = tools.hidden ? "打包全部附件" : "打包所选 "+n+" 个附件";
    }
    function select(on) {
      if (on) show(true);
      for (const box of picks) {
        box.hidden = !on;
        box.checked = false;
      }
      tools.hidden = !on;
      start.hidden = !bulk || on;
      if (bulk) bulk.hidden = on;
      count();
    }
    const bulk = files.length>1 ? button("全部另存为",()=>send(card.id,"saveall")) : null;
    if (bulk) {
      tools.append(all,save,button("取消",()=>select(false)));
      bulk.className = "save-all";
      bar.append(start,tools,bulk,more);
    }
    for (const file of files) {
      const wrap = node("div","file-wrap");
      if (bulk) {
        const box = node("input");
        box.type = "checkbox";
        box.value = file.Index;
        box.setAttribute("aria-label","选择 "+file.Name);
        box.onchange = count;
        picks.push(box);
        wrap.append(box);
      }
      list.append(wrap);
      if (file.Message) {
        wrap.classList.add("mail-file");
        wrap.append(attachedMessage(card,file,files.length === 1 && !data.HTML && !data.Plain?.length));
        continue;
      }
      const downloadFile = button("", () => send(card.id,"save",file.Index),"file");
      downloadFile.title = "另存为 · "+file.Name;
      downloadFile.setAttribute("aria-label",downloadFile.title+" · "+file.Size);
      const icon = node("span","paper");
      const download = node("span","download","↓");
      icon.ariaHidden = download.ariaHidden = "true";
      const text = node("span","filename");
      text.append(node("bdi","cut",file.Name),node("span","size",file.Size));
      downloadFile.append(icon,text,download);
      wrap.append(downloadFile);
    }
    select(false);
    show(card.filesOpen ?? files.length < 4);
    section.append(bar,list);
    card.body.prepend(jump);
    const plain = card.body.querySelector(":scope > .plain");
    // Keep interleaved replies intact. Only put attachments before a trailing quote.
    const quote = plain?.querySelector(":scope > details:last-child");
    if (quote) quote.before(section);
    else card.body.append(section);
  }

  // Change only the blocked local references, including candidates not
  // restored yet. A retry must not navigate the iframe or reload other mail.
  function retryImages(card, retry) {
    const doc = card.body.querySelector("iframe.main")?.contentDocument;
    if (!doc) return;
    const replace = value => {
      for (const [oldURL,newURL] of Object.entries(retry)) value = value.replaceAll(oldURL,newURL);
      return value;
    };
    for (const el of doc.querySelectorAll("link[rel=stylesheet],style,[style],img,source,[background],[data-mailvell-background]")) {
      if (el.localName === "style") {
        const next = replace(el.textContent);
        if (next !== el.textContent) el.textContent = next;
      }
      for (const key of ["href","data-mailvell-href","style","srcset","src","background","data-mailvell-srcset","data-mailvell-src","data-mailvell-background"]) {
        const value = el.getAttribute(key);
        if (!value) continue;
        const next = replace(value);
        if (next !== value) el.setAttribute(key,next);
      }
    }
  }

  // Grant only the IDs visible when the dialog opened. New hits, including
  // further redirects, must be reviewed separately.
  function trackerDetails(card, panel, items) {
    if (locked) return;
    const dialog = node("dialog","tracker-dialog");
    dialog.setAttribute("aria-label","已拦截的图片");
    dialog.onclose = () => dialog.remove();
    dialog.onpointerdown = e => e.stopPropagation();
    const title = node("h2",null,"已拦截的图片");
    const list = node("div","tracker-list");
    const footer = node("footer");
    const close = button("关闭",()=>dialog.close());
    close.autofocus = true;
    const load = group => {
      if (locked || !dialog.open) return;
      dialog.close();
      for (const item of group) send(card.id,"tracker",item.ID);
    };
    const groups = new Map();
    for (const item of items) {
      const key = JSON.stringify([item.Domain,item.Purpose]);
      if (!groups.has(key)) groups.set(key,[]);
      groups.get(key).push(item);
    }
    for (const group of groups.values()) {
      const first = group[0], domain = first.Domain;
      const row = node("section","tracker-row");
      const heading = node("div","row");
      heading.append(node("bdi",null,domain),node("span",null,group.length+" 张"));
      const info = node("p",null,first.Purpose);
      info.id = "tracker-purpose-"+card.id+"-"+first.ID;
      const help = group.find(item=>item.HasHelp);
      if (help) info.append(button("官方说明 ↗",()=>send(card.id,"tracker-help",help.ID)));
      row.append(heading,info);
      const actions = node("div","tracker-actions");
      const once = button("允许加载",()=>load(group));
      once.title = "仅本次加载";
      once.setAttribute("aria-label","仅本次加载 "+domain+" 的图片");
      once.setAttribute("aria-describedby",info.id);
      actions.append(once);
      if (first.Sender) {
        const options = node("div","tracker-options");
        const more = button("▾",()=>expand(options.hidden));
        more.setAttribute("aria-label","更多加载选项");
        function expand(open) {
          options.hidden = !open;
          more.setAttribute("aria-expanded",String(open));
        }
        expand(false);
        actions.append(more);
        const always = button("始终允许此来源（所有用途）",()=>{
          expand(false);
          actions.hidden = true;
          const confirm = node("div","tracker-confirm");
          const scope = node("p");
          scope.append("仅在当前邮箱中，始终允许来自 ",node("bdi",null,first.Sender),
            " 的邮件加载 ",node("bdi",null,domain)," 的所有跟踪图片。发件地址可能被冒用。可在「设置 → 邮件隐私」中移除。");
          const cancel = button("取消",()=>{
            confirm.remove();
            actions.hidden = false;
            more.focus();
          });
          confirm.append(scope,cancel,button("确认始终允许",()=>{
            if (locked || !dialog.open) return;
            dialog.close();
            send(card.id,"tracker-source",first.ID);
          }));
          row.append(confirm);
          cancel.focus();
        });
        options.append(button("仅本次加载",()=>load(group)),always);
        row.append(actions,options);
        row.onkeydown = e => {
          if (e.key !== "Escape") return;
          const cancel = row.querySelector(".tracker-confirm button");
          if (!cancel && options.hidden) return;
          e.preventDefault();
          if (cancel) cancel.click();
          else { expand(false); more.focus(); }
        };
      } else row.append(actions);
      list.append(row);
    }
    if (groups.size > 1) footer.append(button("全部加载",()=>load(items)));
    footer.append(close);
    dialog.append(title,node("p",null,"加载图片后，发件人可能获知你的 IP 地址和阅读时间。"),list,footer);
    panel.append(dialog);
    dialog.showModal();
  }

  window.updateTrackers = updates => {
    for (const update of updates) {
      const card = cards.get(update.Card);
      if (!card || card.content.hidden) continue;
      const restore = anchor();
      let panel = card.body.querySelector(":scope > .trackers");
      if (update.Retry) retryImages(card,update.Retry);
      if (update.Remote && !card.body.querySelector(":scope > .resource-notice")) {
        card.body.querySelector("iframe.main").parentElement.before(imageNotice(card,{Notice:"远程图片未加载",CanLoad:true,Sender:update.Sender}));
      }
      let failure = card.body.querySelector(":scope > .image-failure");
      if (update.Failed) {
        if (!failure) {
          failure = node("div","image-failure");
          failure.append(node("span"),button("重试加载", () => send(card.id,"retry-images")));
          card.body.querySelector("iframe.main").parentElement.before(failure);
        }
        failure.firstChild.textContent = update.Failed+" 张图片加载失败";
      } else if (failure) {
        if (failure.contains(document.activeElement)) card.more.focus({preventScroll:true});
        failure.remove();
      }
      if (!update.Blocked?.length) {
        const focused = panel?.contains(document.activeElement);
        panel?.remove();
        if (focused) card.more.focus({preventScroll:true});
        restore();
        continue;
      }
      if (!panel) {
        panel = node("div","trackers");
        const details = button("详情",()=>trackerDetails(card,panel,panel.items));
        details.setAttribute("aria-label","查看已拦截的图片详情");
        details.setAttribute("aria-haspopup","dialog");
        details.disabled = locked;
        panel.append(node("span"),details);
        card.body.querySelector("iframe.main").parentElement.before(panel);
      }
      panel.items = update.Blocked;
      panel.firstChild.textContent = "已拦截 "+panel.items.length+" 张图片";
      restore();
    }
    return true;
  };

  function imageNotice(card,data) {
    const notice = node("div","notice resource-notice");
    notice.append(node("span",null,data.Notice));
    if (data.CanLoad) {
      const load = button("加载图片", () => send(card.id,"images"));
      load.title = "记住这封邮件的授权。图片服务器可能获知 IP 地址和阅读时间。";
      notice.append(load);
      if (data.Sender) {
        const trust = button("始终允许此发件人", () => send(card.id,"sender"));
        trust.title = "发件地址可能被冒用。可在邮件隐私设置中移除例外。";
        notice.append(trust);
      }
    }
    return notice;
  }

  function body(card, data) {
    const view = card.body;
    card.el.classList.toggle("waiting", !!data.HTML);
    const previousHeight = view.querySelector("iframe.main")?.offsetHeight;
    dispose(card);
    view.replaceChildren();
    if (data.Notice) view.append(imageNotice(card,data));
    view.append(data.HTML ? frameBody(card,data.HTML,previousHeight) : plainBody(card,data.Plain));
    attachments(card,data);
  }

  let copiedTimer;
  const copied = node("div","copied","已复制邮箱地址");
  copied.setAttribute("role","status");
  copied.hidden = true;
  host.append(copied);
  function address(card, field, entry, i) {
    const email = entry.Address;
    if (!email) return node("bdi","address",entry.Name);
    const copy = button("",() => {
      if (locked || !window.getSelection().isCollapsed) return;
      send(card.id,"copy-"+field,i);
      clearTimeout(copiedTimer);
      copied.hidden = false;
      copiedTimer = setTimeout(() => { copied.hidden = true; },1500);
    },"address");
    copy.title = "复制 "+email;
    copy.setAttribute("aria-label",copy.title);
    if (entry.Name && entry.Name !== email) copy.append(node("bdi",null,entry.Name));
    copy.append(node("bdi","email",email),node("span","copy-icon"));
    return copy;
  }

  function create(id) {
    const el = node("article"), header = node("header"), info = node("div","info");
    el.dataset.card = id;
    const first = node("div","row"), sub = node("div","row sub"), content = node("div","content");
    const details = node("div","details"), body = node("div","body");
    const avatar = node("span","avatar"), from = node("div","cut sender"), date = node("time");
    const preview = node("span","cut"), subject = node("div","subject");
    const toggle = button("",() => send(id,"toggle"),"toggle");
    const more = button("收发信息",() => {
      const open = details.hidden;
      details.hidden = !open;
      more.setAttribute("aria-expanded",String(open));
      header.classList.toggle("expanded",open);
    });
    more.setAttribute("aria-expanded","false");
    const palette = button("查看原始配色", () => {
      if (!card.colors) return;
      const restore = anchor();
      card.original = !card.original;
      card.colors(card.original);
      palette.textContent = card.original ? "使用深色配色" : "查看原始配色";
      restore();
    });
    palette.className = "palette";
    palette.hidden = details.hidden = true;
    first.append(from,date);
    sub.append(preview,more);
    info.append(first,sub,subject,details);
    header.append(avatar,info,toggle);
    header.onclick = e => {
      if (!e.target.closest("button,summary,.details") && window.getSelection().isCollapsed) send(id,"header");
    };
    content.append(body);
    content.addEventListener("pointerdown",e => {
      if (!e.target.closest("button,a,summary,.attachments,dialog")) send(id,"select");
    });
    el.append(header,content);
    const card = {children:new Map(),expanded:new Map(),id,el,avatar,from,date,preview,subject,toggle,more,details,content,body,palette};
    return card;
  }

  function detail(label, content) {
    const row = node("div","detail");
    row.append(node("span",null,label),content);
    return row;
  }
  function headers(c,r) {
    c.avatar.textContent = r.Initial;
    let seed = 0;
    for (const ch of r.Name) seed = (seed * 31 + ch.codePointAt(0)) >>> 0;
    c.avatar.style.background = ["#d7e6ff","#f8e0c6","#d5e7e2","#f7e1de","#e6defb"][seed%5];
    c.from.replaceChildren();
    for (const [i,entry] of (r.From||[]).entries()) c.from.append(address(c,"from",entry,i));
    if (!c.from.childElementCount) c.from.textContent = r.Name;
    c.date.textContent = r.Date.slice(5,16).replace("-","月").replace(" ","日 ");
    c.date.title = r.Date;
    c.subject.textContent = r.Subject;
    c.subject.title = r.Subject;
    const summary = [];
    const full = node("details","full-headers");
    full.append(node("summary",null,"查看完整邮件头"));
    c.details.replaceChildren(c.palette);
    for (const [label,group,field] of [["收件人",r.To,"to"],["抄送",r.Cc,"cc"]]) {
      if (!group?.length) continue;
      const names = group.slice(0,2).map(a=>a.Name||a.Address);
      summary.push(label+"  "+names.join("、")+(group.length>2 ? " 等 "+group.length+" 人" : ""));
      const entries = node("div","addresses");
      const add = (start,end) => {
        for (let i=start; i<end; i++) entries.append(address(c,field,group[i],i));
      };
      const visible = Math.min(4,group.length);
      add(0,visible);
      if (visible < group.length) {
        const more = button("另 "+(group.length-visible)+" 人",() => {
          more.remove();
          add(visible,group.length);
          entries.children[visible].focus({preventScroll:true});
        });
        entries.append(more);
      }
      c.details.insertBefore(detail(label,entries),c.palette);
    }
    c.preview.textContent = summary.join("　") || r.Preview;
    c.preview.title = c.preview.textContent;
    if (r.Date) c.details.insertBefore(detail("时间",node("span",null,r.Date)),c.palette);
    c.details.insertBefore(detail("主题",node("span",null,r.Subject)),c.palette);
    for (const [label,value] of r.Details || []) full.append(detail(label,node("span",null,value)));
    if (r.Details?.length) c.details.append(full);
  }

  function update(c, r) {
    c.el.classList.toggle("unread",r.Unread);
    c.el.classList.toggle("open",r.Open);
    // Keep address controls and disclosure state while only the body changes.
    const key = JSON.stringify([r.Name,r.Initial,r.Subject,r.Date,r.Preview,r.From,r.To,r.Cc,r.Details]);
    if (c.headerKey !== key) {
      headers(c,r);
      c.headerKey = key;
    }
    c.toggle.setAttribute("aria-label",(r.Open ? "收起邮件 " : "展开邮件 ")+r.Name);
    c.toggle.setAttribute("aria-expanded",String(r.Open));
    c.content.hidden = !r.Open;
    if (!r.Open) {
      c.el.classList.remove("waiting");
      dispose(c);
      c.body.replaceChildren();
    } else if (r.Body) body(c,r.Body);
    else if (!c.body.childElementCount || c.pending) {
      c.el.classList.toggle("waiting", !r.Retry && c.el.classList.contains("selected"));
      c.body.replaceChildren(r.Retry ? button("重试读取",()=>send(c.id,"retry")) : node("div","loading","正在读取正文…"));
    }
    c.pending = !!c.body.querySelector(":scope > .loading, :scope > button:only-child");
  }

  let selected = 0, scale = 0;
  function reorder(order) {
    const ids = new Set(order);
    for (const [id,card] of cards) {
      if (!ids.has(id)) {
        dispose(card);
        card.el.remove();
        cards.delete(id);
      }
    }
    order.forEach((id,i) => {
      if (!cards.has(id)) cards.set(id,create(id));
      const c = cards.get(id);
      c.toggle.hidden = order.length === 1;
      if (root.children[i] === c.el) return;
      // insertBefore unloads moved subframes in older engines.
      if (c.el.isConnected && root.moveBefore) root.moveBefore(c.el,root.children[i] || null);
      else {
        const frame = c.el.querySelector("iframe.main");
        const children = [...c.children.values()].filter(child => child.el.querySelector("iframe"));
        root.insertBefore(c.el,root.children[i] || null);
        for (const child of children) {
          const nested = child.el.querySelector("iframe");
          child.cleanup?.();
          nested.parentElement.replaceWith(frameBody(child,nested.srcdoc,nested.offsetHeight));
        }
        if (frame) {
          c.cleanup?.();
          frame.parentElement.replaceWith(frameBody(c,frame.srcdoc,frame.offsetHeight));
        }
      }
    });
  }

  window.renderConversation = state => {
    // Deltas within a thread continue to update only the affected cards.
    // Clear immediately when crossing mailbox boundaries or deselecting.
    if (state.Reset || state.Order?.length === 0) {
      clearTimeout(deadline);
      previous?.remove();
      previous = null;
      root.classList.remove("staging");
      root.inert = false;
      // Never keep mail from a different folder underneath a new selection.
      reorder([]);
      announce = 0;
    }
    // The first selection stages against an empty page. The native cover
    // stays in place until commit announces the measured page.
    if (state.Order?.length && !state.Order.some(id => cards.has(id))) stage();
    const restore = anchor();
    const lockChanged = locked !== state.Locked;
    locked = state.Locked;
    if (locked || focus !== state.Focus) root.querySelector(".tracker-dialog[open]")?.close();
    document.documentElement.classList.toggle("dark",state.Dark);
    if (scale !== state.Scale) {
      scale = state.Scale;
      document.documentElement.style.fontSize = (14 * scale)+"px";
      for (const c of cards.values()) {
        c.scale?.();
        for (const child of c.children.values()) child.scale?.();
      }
    }
    if (state.Order) {
      announce = state.Order[0] || 0;
      reorder(state.Order);
    }
    if (selected !== state.Selected) {
      cards.get(selected)?.el.classList.remove("selected");
      selected = state.Selected;
      cards.get(selected)?.el.classList.add("selected");
    }
    for (const r of state.Cards || []) {
      const c = cards.get(r.ID);
      update(c,r);
      if (locked && !lockChanged) for (const b of c.el.querySelectorAll("button")) b.disabled = true;
    }
    const title = cards.values().next().value?.subject.textContent;
    for (const c of cards.values()) c.subject.hidden = c.subject.textContent === title;
    if (lockChanged) for (const b of root.querySelectorAll("button")) b.disabled = locked;
    if (focus !== state.Focus) {
      target?.classList.remove("waiting");
      reading = null;
      focus = state.Focus;
      didScroll = false;
      lastScroll = null;
      resume = state.Resume || null;
      // A lone message starts at the page origin. Aligning its card to
      // the viewport would scroll away the top padding as soon as a tall
      // body arrives, moving the header and divider after the first paint.
      target = cards.size === 1 ? null : cards.get(state.Selected)?.el;
      position();
    } else restore();
    if (didScroll && state.Cards?.length) requestAnimationFrame(() => readThrough(0));
    commitIfReady();
    presented();
    return true;
  };
  return true;
}
