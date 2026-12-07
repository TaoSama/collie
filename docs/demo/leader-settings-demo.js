// Simulate independent Leader settings in the browser-only demo.
(() => {
  let leaderMode = { experimental_leader_mode: false, experimental_leader_max_children: 6, version: 0 };
  const demoFetch = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const path = new URL(typeof input === "string" ? input : input.url, location.href).pathname;
    if (path === "/api/super/leader-mode" && init?.method === "POST") {
      const {
        experimental_leader_mode,
        experimental_leader_max_children: limit = leaderMode.experimental_leader_max_children,
        version,
      } = JSON.parse(init.body);
      if (version !== leaderMode.version) {
        return Response.json({ error: "Leader 模式设置已更新，请重试", leader_mode: leaderMode }, { status: 409 });
      }
      if (!Number.isInteger(limit) || limit < 1 || limit > 20) {
        return Response.json({ error: "单任务并发上限须为 1 至 20 的整数" }, { status: 422 });
      }
      leaderMode = { experimental_leader_mode: !!experimental_leader_mode, experimental_leader_max_children: limit, version: version + 1 };
      return Response.json(leaderMode);
    }
    const result = await demoFetch(input, init);
    if (path === "/api/super/settings" && result.ok) {
      return Response.json({ ...await result.json(), leader_mode: leaderMode }, { headers: result.headers });
    }
    return result;
  };
})();
