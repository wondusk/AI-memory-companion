/* 发布页（GitHub Pages）动态数据。
   页面加载时从 GitHub Releases 读取最新版本，替换掉写死的版本号 / 下载链接 / 包体积 / 更新日志，
   这样发新版只打 tag + 传产物，发布页不用再来改 HTML。
   index.html 里原有的静态内容就是兜底：离线、file:// 预览、或 GitHub 匿名限流（403）时原样保留。 */
(function () {
  'use strict';

  var REPO = 'wondusk/AI-memory-companion';            // 与 amc/internal/updater.DefaultRepo 保持一致
  var API_URL = 'https://api.github.com/repos/' + REPO + '/releases?per_page=15';
  var RELEASES_URL = 'https://github.com/' + REPO + '/releases';
  var CACHE_KEY = 'amc-releaselist-v1';
  var CACHE_MS = 10 * 60 * 1000;                      // 10 分钟内不再打接口，省匿名 60 次/小时额度
  var FETCH_MS = 8000;                                // 接口超时就走兜底，不让人对着转圈
  var SHOW_NOTES = 5;                                 // 更新日志最多渲染几条

  function el(sel) { return document.querySelector(sel); }
  function all(sel) { return Array.prototype.slice.call(document.querySelectorAll(sel)); }

  /* ---------- 版本比较：与 amc/internal/updater.parseVersion 同口径 ---------- */
  function versionParts(raw) {
    var s = String(raw || '').replace(/^[vV]/, '');
    var cut = s.search(/[-+]/);
    if (cut >= 0) s = s.slice(0, cut);
    var parts = s.split('.');
    return [Number(parts[0]) || 0, Number(parts[1]) || 0, Number(parts[2]) || 0];
  }
  function compareVersion(a, b) {
    var x = versionParts(a), y = versionParts(b), i;
    for (i = 0; i < 3; i++) { if (x[i] !== y[i]) return x[i] - y[i]; }
    return 0;
  }
  function versionOf(tag) { return String(tag || '').replace(/^[vV]/, ''); }

  /* ---------- 产物挑选：先按命名规范，再放宽到扩展名 ---------- */
  function pickAsset(release, kind) {
    var assets = (release && release.assets) || [], i, name;
    var byExt = kind === 'setup' ? /\.exe$/i : /\.zip$/i;
    for (i = 0; i < assets.length; i++) {
      name = String(assets[i].name || '');
      if (!byExt.test(name)) continue;
      if (kind === 'setup' ? /-setup-/i.test(name) : /portable/i.test(name)) return assets[i];
    }
    for (i = 0; i < assets.length; i++) {
      name = String(assets[i].name || '');
      if (byExt.test(name)) return assets[i];
    }
    return null;
  }

  function formatSize(bytes) {
    var n = Number(bytes);
    if (!isFinite(n) || n <= 0) return '';
    return (n / 1048576).toFixed(1) + ' MB';          // 与 docs/RELEASE-*.md 的「约 57 MB」同口径（MiB）
  }
  function dayOf(iso) {
    var s = String(iso || '');
    return s.length >= 10 ? s.slice(0, 10) : '';      // 取 UTC 日期，和 CHANGELOG 一致
  }
  function ago(iso) {
    var t = Date.parse(String(iso || ''));
    if (isNaN(t)) return '';
    var min = Math.floor((Date.now() - t) / 60000);
    if (min < 1) return '刚刚发布';
    if (min < 60) return min + ' 分钟前发布';
    var hour = Math.floor(min / 60);
    if (hour < 24) return hour + ' 小时前发布';
    var day = Math.floor(hour / 24);
    if (day < 31) return day + ' 天前发布';
    return '';
  }

  /* ---------- 发布说明渲染：先整体转义，再只放行常用 Markdown ---------- */
  function escapeHtml(text) {
    return String(text == null ? '' : text).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  function safeHref(raw) {
    var s = String(raw || '').replace(/&amp;/g, '&').trim();
    return /^(https?:\/\/|mailto:|\/(?!\/)|#)/i.test(s) ? s : '';
  }
  function inlineHtml(line) {
    var out = line.replace(/`([^`]+)`/g, function (m, code) { return '<code>' + code + '</code>'; });
    out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, function (m, text, href) {
      var url = safeHref(href);
      if (!url) return text;
      return '<a href="' + url.replace(/&/g, '&amp;').replace(/"/g, '&quot;') +
        '" target="_blank" rel="noreferrer">' + text + '</a>';
    });
    return out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  }
  function notesToHtml(body) {
    var lines = escapeHtml(body).replace(/\r\n?/g, '\n').split('\n');
    var html = '', list = null, line, match, i;
    function closeList() {
      if (list) html += '<' + list.tag + '>' + list.items.join('') + '</' + list.tag + '>';
      list = null;
    }
    for (i = 0; i < lines.length; i++) {
      line = lines[i].trim();
      if (!line) { closeList(); continue; }
      if ((match = line.match(/^(#{1,4})\s+(.*)$/))) {
        closeList();
        if (match[2]) html += '<h4>' + inlineHtml(match[2]) + '</h4>';
        continue;
      }
      if ((match = line.match(/^[-*+]\s+(.*)$/))) {
        if (!list || list.tag !== 'ul') { closeList(); list = { tag: 'ul', items: [] }; }
        list.items.push('<li>' + inlineHtml(match[1]) + '</li>');
        continue;
      }
      if ((match = line.match(/^\d+[.)]\s+(.*)$/))) {
        if (!list || list.tag !== 'ol') { closeList(); list = { tag: 'ol', items: [] }; }
        list.items.push('<li>' + inlineHtml(match[1]) + '</li>');
        continue;
      }
      closeList();
      html += '<p>' + inlineHtml(line) + '</p>';
    }
    closeList();
    return html;
  }
  /* 发布说明开头若又是一行「v0.3.0 …」标题，会和右侧标题重复，丢掉 */
  function stripTitle(body, version) {
    var lines = String(body || '').replace(/\r\n?/g, '\n').split('\n'), i, line, head;
    for (i = 0; i < lines.length; i++) {
      line = lines[i].trim();
      if (!line) continue;
      head = line.replace(/^#{1,4}\s*/, '').toLowerCase();
      if (version && (head.indexOf(version.toLowerCase()) >= 0 || head.indexOf('v' + version.toLowerCase()) >= 0)) lines[i] = '';
      break;
    }
    return lines.join('\n');
  }
  /* ---------- 渲染 ---------- */
  function itemHtml(release, isLatest) {
    var version = versionOf(release.tag_name);
    var page = release.html_url || (RELEASES_URL + '/latest');
    var title = String(release.name || '').trim() || (version ? version + ' 更新' : '新版本');
    var notes = notesToHtml(stripTitle(release.body || '', version));
    var day = dayOf(release.published_at || release.created_at);
    var tags = '';
    if (isLatest) tags += '<span class="release-tag">最新</span>';
    if (release.prerelease) tags += '<span class="release-tag warn">预发布</span>';
    return '<div class="release-item">' +
      '<div class="release-version">' +
      '<a href="' + escapeHtml(page) + '" target="_blank" rel="noreferrer">' + escapeHtml(version || release.tag_name || '') + '</a>' +
      '<time datetime="' + escapeHtml(release.published_at || '') + '">' + escapeHtml(day) + '</time>' +
      '</div>' +
      '<div class="release-body"><h3>' + escapeHtml(title) + tags + '</h3>' +
      (notes || '<p>本次发布没有填写说明，详见 GitHub Release 页面。</p>') +
      '</div></div>';
  }

  /* hero 版本行 + 两张下载卡 */
  function renderLatest(release) {
    var version = versionOf(release.tag_name);
    if (version) all('[data-release="version"]').forEach(function (n) { n.textContent = version; });
    all('[data-release="channel"]').forEach(function (n) { n.textContent = release.prerelease ? '预发布版' : '正式版'; });
    ['setup', 'portable'].forEach(function (kind) {
      var asset = pickAsset(release, kind);
      var url = asset && asset.browser_download_url ? String(asset.browser_download_url) : (RELEASES_URL + '/latest');
      var size = asset ? formatSize(asset.size) : '';
      all('[data-download="' + kind + '"]').forEach(function (a) {
        a.setAttribute('href', url);
        a.setAttribute('target', '_blank');
        a.setAttribute('rel', 'noreferrer');
      });
      all('[data-download-size="' + kind + '"]').forEach(function (n) {
        n.textContent = size ? '约 ' + size : '见 Releases';
      });
      if (size) all('[data-release-size="' + kind + '"]').forEach(function (n) { n.textContent = size; });
    });
  }

  function renderList(releases) {
    var box = el('#release-list');
    if (!box) return;
    var count = releases.length < SHOW_NOTES ? releases.length : SHOW_NOTES;
    var html = '', i;
    for (i = 0; i < count; i++) html += itemHtml(releases[i], i === 0);
    if (html) box.innerHTML = html;
  }

  function setStatus(text, state) {
    var node = el('#release-status');
    if (!node) return;
    node.textContent = text;
    node.setAttribute('data-state', state || 'idle');
  }

  function applyReleases(releases, fromCache) {
    var latest = releases[0];
    renderLatest(latest);
    renderList(releases);
    var version = versionOf(latest.tag_name);
    var parts = ['已同步 GitHub Releases'];
    if (version) parts.push('最新 v' + version);
    var day = dayOf(latest.published_at || latest.created_at);
    if (day) parts.push(day);
    var late = ago(latest.published_at || latest.created_at);
    if (late) parts.push(late);
    if (fromCache) parts.push('本次用缓存');
    setStatus(parts.join(' · '), 'ok');
  }

  /* ---------- 缓存与请求 ---------- */
  function readCache() {
    try {
      var raw = localStorage.getItem(CACHE_KEY);
      if (!raw) return null;
      var obj = JSON.parse(raw);
      if (!obj || !obj.saved_at || Date.now() - Number(obj.saved_at) > CACHE_MS) return null;
      return obj.releases && obj.releases.length ? obj.releases : null;
    } catch (e) { return null; }
  }
  function writeCache(releases) {
    try {
      localStorage.setItem(CACHE_KEY, JSON.stringify({ saved_at: Date.now(), releases: releases }));
    } catch (e) { /* 隐私模式禁用 storage 时只丢缓存 */ }
  }
  /* /releases 按创建时间倒排，这里按语义版本重排，保证「最新」不会出现 0.9.0 排在 0.10.0 前 */
  function normalize(payload) {
    var src = Array.isArray(payload) ? payload : [];
    var out = [], i, r;
    for (i = 0; i < src.length; i++) {
      r = src[i];
      if (!r || r.draft || !r.tag_name) continue;
      out.push(r);
    }
    out.sort(function (a, b) { return compareVersion(b.tag_name, a.tag_name); });
    return out;
  }

  function load() {
    var cached = readCache();
    if (cached) { applyReleases(cached, true); return; }
    if (!window.fetch || !/^https?:$/.test(location.protocol)) {
      setStatus('本地预览：显示页面内置的版本信息', 'fail');
      return;
    }
    setStatus('正在同步 GitHub Releases…', 'loading');
    var ctrl = window.AbortController ? new AbortController() : null;
    var timer = ctrl ? setTimeout(function () { ctrl.abort(); }, FETCH_MS) : null;
    fetch(API_URL, {
      headers: { accept: 'application/vnd.github+json' },
      cache: 'no-store',
      signal: ctrl ? ctrl.signal : undefined
    }).then(function (res) {
      if (!res.ok) throw new Error('HTTP ' + res.status);
      return res.json();
    }).then(function (payload) {
      var releases = normalize(payload);
      if (!releases.length) throw new Error('仓库还没有可用的 Release');
      writeCache(releases);
      applyReleases(releases, false);
    })['catch'](function () {
      setStatus('GitHub 接口暂时不可用（可能是限流），显示的是页面内置版本信息', 'fail');
    }).then(function () {
      if (timer) clearTimeout(timer);
    });
  }

  load();
})();
