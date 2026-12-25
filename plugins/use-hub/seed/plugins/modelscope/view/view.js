// 魔搭社区自带的结果视图。容器（模型仓库）只负责外壳：标签条、搜索框、详情区；
// 结果行长什么样由这一家自己决定，平台不替它排。
//
// 约定：定义 renderItem(rep, group)，返回一行结果里主列的 HTML。
// 可用的是平台给的那几个只读助手：esc / t / fmtNum / relTime / capTags / famLabel。
// 行外层的点击、选中态、发布方头像由容器负责，视图只管主列。
function renderItem(rep, g){
  const desc = rep.description || (rep.tasks || []).join(" · ") || "";
  const dl = Math.max(...g.list.map(x => x.downloads || 0));
  const likes = Math.max(...g.list.map(x => x.likes || 0));
  const when = g.list.map(x => x.last_modified).filter(Boolean).sort().pop();
  const caps = capTags(rep.tags).filter(c => c.label !== "GGUF");
  return `
  <div class="hub-item-main">
    <div class="hub-item-title">
      <span class="name">${esc(famLabel(rep))}</span>
      <span class="hub-ver src">魔搭</span>
      ${g.list.length > 1 ? `<span class="hub-ver">${t("{n} 个版本", {n: g.list.length})}</span>` : ""}
      ${g.gguf ? `<span class="hub-ver ok">GGUF</span>` : `<span class="hub-ver">${t("仅原始权重")}</span>`}
    </div>
    <div class="hub-item-desc">${esc(desc)}</div>
    <div class="hub-item-meta">
      <span>↓ ${fmtNum(dl)}</span><span>☆ ${fmtNum(likes)}</span>
      ${relTime(when) !== "—" ? `<span>${relTime(when)}</span>` : ""}
    </div>
    ${caps.length ? `<div class="hub-caps">${caps.map(c => `<span>${c.icon} ${c.label}</span>`).join("")}</div>` : ""}
  </div>`;
}