import { useEffect } from "react";

/**
 * 同型隐患修复（老板令 2026-12-04「必须修」）：keep-alive 页签切回时重拉数据。
 * 页签壳 display 切换不卸载组件，仅靠挂载加载会在切回时显示旧数据；
 * 总览页（Dash）已按缺陷①修法单独接入，本钩子将其余动态页统一收口。
 *
 * @param paths 本页面在注册表中的路径（含自身；多路径页面传数组）
 * @param refresh 切回时执行的重拉动作（应为挂载时同一取数函数）
 */
export function useRefreshOnTabActivate(paths: string | string[], refresh: () => void) {
  const list = Array.isArray(paths) ? paths : [paths];
  useEffect(() => {
    const onActivate = (e: Event) => {
      if (list.includes((e as CustomEvent<string>).detail)) refresh();
    };
    window.addEventListener("taoops_tab_activated", onActivate);
    return () => window.removeEventListener("taoops_tab_activated", onActivate);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refresh, ...list]);
}
