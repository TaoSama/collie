# 消息富文本

Collie 的回复和会话中的 Agent 回复可以在普通 Markdown 里展示提示、指标、流程和检查卡片。代码块语言名后面的文字用作图表或卡片标题。

- 在引用块首行写 `> [!NOTE]`、`> [!TIP]`、`> [!IMPORTANT]`、`> [!WARNING]` 或 `> [!CAUTION]`。其后继续用 `>` 写正文。
- 任务列表用 `- [ ] 待办` 和 `- [x] 已完成`。按键用 `<kbd>Enter</kbd>`，轻高亮用 `==关键结果==`。
- 实体胶囊用 `[[发布计划|观测窗口结束后再继续]]`。点击胶囊可看竖线后的说明。
- `kpi` 代码块的每行是「名称 | 值 | 可选说明」。
- `timeline` 代码块的每行是「状态 | 说明」。状态支持 `done`、`running`、`failed`、`pending`。
- `mermaid` 代码块支持 `flowchart` 和 `graph`。用 `%% @note 节点ID 说明内容` 给节点加可点击的说明。放大后可展开源码。
- `svg` 代码块接受图形、路径、文字、渐变和裁剪等 SVG 元素。为图形加 `aria-label` 和 `data-note` 可提供可点击的说明。渲染器清洗元素、属性和样式引用，保留同一张图内的渐变与裁剪引用。
- `html-card` 代码块在沙箱里显示结构化 HTML，例如折叠项 `<details>`，以及 `<label><input type="checkbox">已核对</label>`。卡片继承当前主题，正文可滚动。可用开头的 `<!-- height: 180 -->` 设置卡片高度（80 至 420 像素）。

指标和进度示例

~~~
```kpi
发布耗时 | 8 分 24 秒 | 较上次缩短 31%
通过率 | 99.8%
```

```timeline
done | 部署至灰度分组
running | 观察下一个窗口
pending | 扩大灰度比例
```
~~~

离线流程图使用 `@mermaid-js/tiny@12.4.0` 发行包中的 `dist/mermaid.tiny.js`。MIT 许可证及随包发布的第三方声明位于 `web/vendor/mermaid/`。渲染代码与发行版一起由 Collie 提供并由服务工作线程预缓存。分发文件的 SHA-256 为 `a8dfc9308a24d5615530800936a4837391746c9c0d9271a4f6e9fc6e45f7eb6f`。 [发行包](https://www.npmjs.com/package/@mermaid-js/tiny/v/12.4.0)
