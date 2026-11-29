// Shared by the page and the service worker. Files stay on this device
// until the user chooses a conversation and confirms.
(() => {
  "use strict";

  const MAX_MB = 25; // maxUpload in internal/collie/upload.go
  const MAX_BYTES = MAX_MB * 1024 * 1024;
  const LIFETIME = 30 * 60 * 1000;
  let opening;

  function open() {
    return opening ||= new Promise((resolve, reject) => {
      const request = indexedDB.open("collie-compose", 1);
      request.onupgradeneeded = () => {
        request.result.createObjectStore("shares").createIndex("expires", "expires");
        request.result.createObjectStore("draftFiles");
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    }).catch((err) => { opening = null; throw err; });
  }

  async function transaction(store, mode, run) {
    const db = await open();
    return new Promise((resolve, reject) => {
      const tx = db.transaction(store, mode);
      const result = run(tx.objectStore(store));
      tx.oncomplete = () => resolve(result?.result);
      tx.onabort = () => reject(tx.error || new Error("本机存储操作中断"));
    });
  }

  const prune = () => transaction("shares", "readwrite", (store) => {
    const request = store.index("expires").openCursor(IDBKeyRange.upperBound(Date.now()));
    request.onsuccess = () => {
      const cursor = request.result;
      if (cursor) { cursor.delete(); cursor.continue(); }
    };
  });
  const putShare = (id, record) => transaction("shares", "readwrite", (s) => s.put(record, id));
  const updateShare = (id, record) => transaction("shares", "readwrite", (s) => {
    const request = s.getKey(id);
    request.onsuccess = () => { if (request.result && record.expires > Date.now()) s.put(record, id); };
  });
  const deleteShare = (id) => transaction("shares", "readwrite", (s) => s.delete(id));
  async function getShare(id, consume = false) {
    const record = await transaction("shares", consume ? "readwrite" : "readonly", (s) => {
      const request = s.get(id);
      if (consume) request.onsuccess = () => { if (request.result) s.delete(id); };
      return request;
    });
    return record?.expires > Date.now() ? record : null;
  }

  function shareItems(form) {
    const items = [];
    for (const file of form.getAll("files")) {
      if (typeof file === "string" || !file.name) continue;
      const kind = file.type.startsWith("image/") ? "image" : file.type === "application/pdf" || /\.pdf$/i.test(file.name) ? "pdf" : "file";
      const big = file.size > MAX_BYTES;
      items.push({ kind, name: file.name, size: file.size, big, ...(big ? {} : { file }) });
    }
    const value = (k) => {
      const v = form.get(k);
      return typeof v === "string" ? v.trim() : "";
    };
    const title = value("title"), text = value("text"), url = value("url");
    // Some Android apps put the link in EXTRA_TEXT, including Chrome.
    const isLink = (s) => /^https?:\/\/[^\s]+$/i.test(s);
    if (text) items.push({ kind: isLink(text) ? "link" : "text", text });
    if (url && url !== text) items.push({ kind: "link", text: url });
    if (!text && !url && !items.length && title) items.push({ kind: "text", text: title });
    return items;
  }

  const draftKey = (composer, scope, machine) => JSON.stringify([composer, scope, machine]);
  const draftRecords = () => transaction("draftFiles", "readonly", (s) => s.getAll());
  const putDraftFiles = (key, files) => transaction("draftFiles", "readwrite", (s) =>
    files.length ? s.put({ key, files }, key) : s.delete(key));
  const clearDraftFiles = () => transaction("draftFiles", "readwrite", (s) => s.clear());

  globalThis.collieShareStorage = {
    MAX_MB, LIFETIME, shareItems, prune, putShare, getShare, updateShare, deleteShare,
    draftKey, draftRecords, putDraftFiles, clearDraftFiles,
  };
})();
