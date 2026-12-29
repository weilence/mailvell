(() => {
  "use strict";
  const root = document.getElementById("conversation");
  if (!root) return false;
  if (window.renderConversation) return true;
  const cards = new Map();
  let focus = 0, target = null, locked = false;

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

  // Follow explicit navigation only until the reader takes control. Preserve
  // the top visible card across subsequent changes to earlier messages.
  function release() {
    target?.classList.remove("waiting");
    target = null;
  }
  for (const event of ["wheel","pointerdown","touchstart","keydown"]) {
    window.addEventListener(event, release, { capture:true, passive:true });
  }
  function anchor() {
    if (target) return () => target?.scrollIntoView({block:"start"});
    for (const el of root.children) {
      const rect = el.getBoundingClientRect();
      if (rect.bottom > 0) return () => {
        if (el.isConnected) window.scrollBy(0, el.getBoundingClientRect().top - rect.top);
      };
    }
    return () => {};
  }

  // A card anchor cannot see reflow *inside* a message. Capture a visible
  // paragraph while scrolling, before the next image changes its offset.
  let reading = null;
  window.addEventListener("scroll", () => {
    reading = null;
    if (target) return;
    const x = Math.floor(innerWidth / 2), y = 24;
    const frame = document.elementFromPoint(x,y);
    if (frame?.tagName !== "IFRAME") return;
    const rect = frame.getBoundingClientRect();
    const doc = frame.contentDocument;
    const el = doc?.elementFromPoint(x-rect.left, y-rect.top);
    if (!el || el === doc.body || el === doc.documentElement) return;
    reading = {frame, el, top:el.getBoundingClientRect().top};
  }, {passive:true});

  function frameBody(card, source, previousHeight) {
    const frame = node("iframe");
    frame.title = "邮件正文";
    if (previousHeight) frame.style.height = previousHeight + "px";
    // Same-origin access is for the parent observer only. Never add
    // allow-scripts. No sender node or stylesheet enters the outer document.
    frame.setAttribute("sandbox", "allow-same-origin");
    frame.referrerPolicy = "no-referrer";
    frame.srcdoc = source;
    const slot = node("div");
    slot.style.minHeight = previousHeight ? previousHeight+"px" : "5rem";
    slot.append(frame);
    let observer, pendingFrame, imageFrame, imageTimer;
    const timeout = setTimeout(() => {
      cancelAnimationFrame(pendingFrame);
      send(card.id,"plain");
    }, 8000);

    // A local document usually fires load immediately. Remote images can
    // hold it open, so also listen for the parser in the new srcdoc document.
    function attach() {
      if (!frame.isConnected || observer) return;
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
      let changedAt = 0, burst = 0;
      const measure = () => {
        if (!frame.isConnected) return;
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
        card.el.classList.remove("waiting");
        restore();
        if (!target && reading?.frame === frame && reading.el.isConnected) {
          const top = reading.el.getBoundingClientRect().top;
          window.scrollBy(0, top-reading.top);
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
      doc.addEventListener("pointerdown", () => send(card.id,"select"), true);
      doc.addEventListener("click", e => {
        const a = e.target.closest("a,area");
        if (!a) return;
        e.preventDefault();
        const match = /^https:\/\/mailvell-preview\.invalid\/link\/(\d+)$/.exec(a.getAttribute("href"));
        if (match && e.isTrusted) send(card.id,"link",Number(match[1]));
      }, true);
      measure();

      // Keep remote requests out of the initial srcdoc navigation. Give the
      // text a paint opportunity first, even when an image stalls indefinitely.
      const images = doc.querySelectorAll("img[data-mailvell-src], img[data-mailvell-srcset], source[data-mailvell-srcset], [data-mailvell-background]");
      if (!images.length) return;
      function loadImages() {
        clearTimeout(imageTimer);
        cancelAnimationFrame(imageFrame);
        if (!frame.isConnected || frame.contentDocument !== doc) return;
        for (const el of images) {
          for (const attr of ["srcset", "src", "background"]) {
            const key = "data-mailvell-" + attr;
            if (!el.hasAttribute(key)) continue;
            el.setAttribute(attr, el.getAttribute(key));
            el.removeAttribute(key);
          }
        }
      }
      imageFrame = requestAnimationFrame(() => { imageFrame = requestAnimationFrame(loadImages); });
      // Background windows can suspend animation frames.
      imageTimer = setTimeout(loadImages, 100);
    }
    frame.addEventListener("load", attach);
    // A hidden native window may suspend animation frames. Also check
    // once after navigation has had a chance to commit the new document.
    const committed = setTimeout(attach, 0);
    const background = setTimeout(attach, 50);
    card.cleanup = () => {
      if (reading?.frame === frame) reading = null;
      frame.removeEventListener("load", attach);
      clearTimeout(committed);
      clearTimeout(background);
      clearTimeout(timeout);
      cancelAnimationFrame(pendingFrame);
      clearTimeout(imageTimer);
      cancelAnimationFrame(imageFrame);
      observer?.disconnect();
      card.scale = card.cleanup = null;
    };
    return slot;
  }

  function plainBody(card, blocks) {
    const plain = node("div","plain");
    let quote;
    for (const block of blocks) {
      const line = node("div");
      if (block.Depth) {
        if (!quote) {
          quote = node("details");
          const summary = node("summary",null,"展开引用");
          quote.ontoggle = e => { summary.textContent = e.target.open ? "收起引用" : "展开引用"; };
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
      for (const run of block.Runs) {
        if (!run.Link) { line.append(run.Text); continue; }
        const link = node("a",null,run.Text);
        link.href = "#";
        link.onclick = e => { e.preventDefault(); send(card.id,"link",run.Link-1); };
        line.append(link);
      }
    }
    return plain;
  }

  function body(card, data) {
    const view = card.body;
    card.el.classList.toggle("waiting", !!data.HTML);
    const previousHeight = view.querySelector("iframe")?.offsetHeight;
    card.cleanup?.();
    view.replaceChildren();
    if (data.Notice) {
      const notice = node("div","notice");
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
      view.append(notice);
    }
    view.append(data.HTML ? frameBody(card,data.HTML,previousHeight) : plainBody(card,data.Plain));
    data.Files?.forEach((file,i) => view.append(button("另存为 · "+file, () => send(card.id,"save",i),"file")));
    const actions = node("div","actions");
    const modes = ["回复","全部回复","转发"];
    if (data.List) modes.push("回复至邮件列表");
    modes.forEach((mode,i) => actions.append(button(mode, () => send(card.id,"respond",i))));
    view.append(actions);
  }

  function create(id) {
    const el = node("article"), header = node("header"), info = node("div","info");
    const first = node("div","row"), sub = node("div","row sub"), content = node("div","content");
    const details = node("div","details"), body = node("div","body");
    const avatar = node("span","avatar"), from = node("div","cut"), date = node("time"), preview = node("span","cut");
    const toggle = button("",() => send(id,"toggle"),"toggle");
    const more = button("详情",() => {
      details.hidden = !details.hidden;
      more.textContent = details.hidden ? "详情" : "收起";
      more.setAttribute("aria-expanded", String(!details.hidden));
    });
    details.hidden = true;
    first.append(from,date);
    sub.append(preview,more);
    info.append(first,sub);
    header.append(avatar,info,toggle);
    header.onclick = e => {
      if (!toggle.hidden && !e.target.closest("button") && window.getSelection().isCollapsed) send(id,"toggle");
    };
    content.append(details,body);
    content.addEventListener("pointerdown",e => {
      if (!e.target.closest("button,a,summary")) send(id,"select");
    });
    el.append(header,content);
    return {id,el,avatar,from,date,preview,toggle,more,details,content,body};
  }

  function update(c, r) {
    c.el.classList.toggle("unread",r.Unread);
    c.avatar.textContent = r.Initial;
    c.from.replaceChildren(node("strong",null,r.Name),node("small",null,r.Address ? " <"+r.Address+">" : ""));
    c.from.title = c.from.textContent;
    c.date.textContent = r.Date;
    c.preview.textContent = r.Open ? r.To : r.Preview;
    c.preview.title = c.preview.textContent;
    c.toggle.textContent = r.Open ? "⌃" : "⌄";
    c.toggle.setAttribute("aria-label",(r.Open ? "收起邮件 " : "展开邮件 ")+r.Name);
    c.toggle.setAttribute("aria-expanded",String(r.Open));
    c.more.hidden = !r.Open;
    c.content.hidden = !r.Open;
    c.details.replaceChildren();
    for (const [label,value] of r.Details || []) {
      const row = node("div");
      row.append(node("span",null,label),node("span",null,value));
      c.details.append(row);
    }
    if (!r.Open) {
      c.el.classList.remove("waiting");
      c.cleanup?.();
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
        card.cleanup?.();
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
        const frame = c.el.querySelector("iframe");
        root.insertBefore(c.el,root.children[i] || null);
        if (frame) {
          c.cleanup?.();
          frame.parentElement.replaceWith(frameBody(c,frame.srcdoc,frame.offsetHeight));
        }
      }
    });
  }

  window.renderConversation = state => {
    const restore = anchor();
    const lockChanged = locked !== state.Locked;
    locked = state.Locked;
    document.documentElement.classList.toggle("dark",state.Dark);
    if (scale !== state.Scale) {
      scale = state.Scale;
      document.documentElement.style.fontSize = (14 * scale)+"px";
      for (const c of cards.values()) c.scale?.();
    }
    if (state.Order) reorder(state.Order);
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
    if (lockChanged) for (const b of root.querySelectorAll("button")) b.disabled = locked;
    if (focus !== state.Focus) {
      target?.classList.remove("waiting");
      reading = null;
      focus = state.Focus;
      target = cards.get(state.Selected)?.el;
      target?.scrollIntoView({block:"start"});
    } else restore();
    return true;
  };
  return true;
})()
