"""Normalize card DSL and the packed element tree delivered to Feishu web clients."""
import json
import logging
import re
from itertools import groupby
from urllib.parse import urlparse

log = logging.getLogger("larkx")
TEXT_MOST = 12000
MEDIA_KEY = re.compile(r"[A-Za-z0-9_-]{1,256}")
VIEW_NODES = 320
VIEW_DEPTH = 16


def obj(value):
    return value if isinstance(value, dict) else {}


def seq(value):
    return value if isinstance(value, list) else []


def content(value):
    for _ in range(6):
        if isinstance(value, str):
            return value.strip()[:TEXT_MOST]
        data = obj(value)
        value = (data.get("content") or data.get("innerText") or data.get("inner_text") or data.get("text")
                 or data.get("zh_cn") or data.get("zh-CN") or data.get("en_us") or data.get("en-US"))
        if not value:
            localized = obj(data.get("i18n_content") or data.get("i18nContent"))
            for locale in ("zh_cn", "zh-CN", "zh_CN", "en_us", "en-US", "en_US"):
                value = localized.get(locale)
                if isinstance(value, str) and value.strip():
                    break
            else:
                value = next((text for text in localized.values() if isinstance(text, str) and text.strip()), data.get("property"))
        if value is None:
            break
    return ""


def json_obj(value):
    if isinstance(value, (str, bytes)) and len(value) <= 1 << 20:
        try:
            return obj(json.loads(value))
        except (ValueError, RecursionError):
            log.debug("message content is not a JSON object")
    return obj(value)


def media_key(value):
    return value if isinstance(value, str) and MEDIA_KEY.fullmatch(value) else ""


def node(kind, text="", children=None, url="", key="", tone="", action="", value="", placeholder="", name="",
         disabled=False, options=None, **layout):
    return {k: v for k, v in dict(
        kind=kind, text=text, children=children, url=url, key=key, tone=tone,
        action=action, value=value, placeholder=placeholder, name=name, disabled=disabled, options=options, **layout,
    ).items() if v}


def property_of(data):
    return obj(data.get("property")) or data


def card_text(value, depth=0):
    if isinstance(value, str) or depth >= 4:
        return content(value) if depth < 4 else ""
    data = obj(value)
    p = property_of(data)
    text = content(p) or content(data)
    if text:
        return text
    return " ".join(filter(None, (card_text(e, depth + 1) for e in seq(p.get("elements"))[:32])))[:TEXT_MOST]


def open_links(data):
    multi = obj(data.get("multi_url") or data.get("multiUrl") or data.get("url"))
    yield from (data.get("url"), data.get("href"), data.get("default_url"), data.get("defaultUrl"),
                multi.get("url"), multi.get("default_url"), multi.get("defaultUrl"), data.get("pc_url"),
                data.get("pcUrl"), multi.get("pc_url"), multi.get("pcUrl"),
                data.get("ios_url"), data.get("android_url"), multi.get("ios_url"), multi.get("android_url"))


def link_of(data):
    behaviors = (obj(b) for b in seq(data.get("behaviors")))
    packed = (obj(a) for a in seq(data.get("actions")))
    sources = [data, obj(data.get("action"))]
    sources.extend(b for b in behaviors if b.get("type") == "open_url")
    sources.extend(obj(a.get("action")) for a in packed if a.get("type") == "open_url")
    for source in sources:
        for url in open_links(source):
            url = content(url)
            if re.match(r"https?://[^\s]+$", url, re.I):
                return url
    return ""


def allowed_action_url(raw):
    if not isinstance(raw, str):
        return False
    try:
        url = urlparse(raw)
        host = (url.hostname or "").lower()
    except ValueError:
        return False
    return (url.scheme == "https" and not url.username and not url.password
            and any(host.endswith(s) for s in (".feishu.cn", ".larksuite.com", ".larkoffice.com")))


def card_style(n):
    border = obj(n.get("border"))
    return dict(
        background=content(n.get("backgroundStyle") or n.get("background_style")
                           or n.get("backgroundColor") or n.get("background_color")),
        border=(content(n.get("borderColor") or n.get("border_color") or border.get("borderColor")
                        or border.get("color")) or "grey") if (n.get("hasBorder") or n.get("has_border") or border) else "",
    )


def confirmation(n):
    confirm = n.get("confirm")
    if not isinstance(confirm, dict):
        return {}
    return dict(confirm_title=card_text(confirm.get("title")) or "确认操作", confirm_text=card_text(confirm.get("text")))


def action_id(n):
    for action in seq(n.get("actions")):
        action = obj(action)
        if action.get("type") == "action_request":
            packed_id = content(obj(action.get("action")).get("actionID"))
            if packed_id:
                return packed_id
    direct_id = content(n.get("action_id") or n.get("element_id"))
    for behavior in seq(n.get("behaviors")):
        behavior = obj(behavior)
        if behavior.get("type") == "callback":
            return content(behavior.get("action_id")) or direct_id or content(n.get("name"))
    return direct_id


class CardTree:
    def card_image(self, n):
        ref = n.get("imageID") or n.get("image_id") or n.get("img_id")
        resource = obj(self.images.get(str(ref))) if ref else {}
        key = next(filter(None, map(media_key, (
            resource.get("token"), resource.get("originKey"), n.get("img_key"), n.get("image_key"),
        ))), "")
        return node("image", self.take(card_text(n.get("alt")) or content(resource.get("alt"))), key=key)

    def card_list(self, items, depth):
        roots, stack = [], []
        for item in seq(items):
            if self.left <= 0:
                break
            self.left -= 1
            item = obj(item)
            level = item.get("level")
            level = min(len(stack), max(level, 0), VIEW_DEPTH - depth) if type(level) is int else 0
            children = self.card(item.get("elements"), depth + 1)
            if not children:
                continue
            kind = "ordered" if item.get("type") == "ol" else "list"
            if len(stack) > level:
                del stack[level + 1:]
            if len(stack) <= level or stack[level]["kind"] != kind:
                target = roots if level == 0 else stack[level - 1]["children"][-1]["children"]
                group = {"kind": kind, "children": []}
                target.append(group)
                stack[level:] = [group]
            stack[level]["children"].append(node("item", children=children))
        return roots

    def card(self, values, depth=0):
        out = []
        for value in seq(values):
            if self.left <= 0 or depth > VIEW_DEPTH:
                break
            self.left -= 1
            n = obj(value)
            tag = n.get("tag")
            n = property_of(n)
            text_obj = n.get("text")
            text = content(n.get("content")) or card_text(text_obj)
            if tag == "markdown" and n.get("elements"):
                # Packed markdown contains inline elements, with br separating lines.
                for is_break, line in groupby(seq(n["elements"]), key=lambda elem: obj(elem).get("tag") == "br"):
                    if not is_break:
                        children = self.card(list(line), depth + 1)
                        inline = []
                        for child in children:
                            if child["kind"] in ("text", "link", "mention", "code"):
                                inline.append(child)
                                continue
                            if inline:
                                out.append(node("paragraph", children=inline))
                                inline = []
                            out.append(child)
                        if inline:
                            out.append(node("paragraph", children=inline))
                continue
            children = self.card(n.get("elements") or n.get("columns") or (n.get("actions") if tag == "action" else None), depth + 1)
            if tag == "markdown" or tag == "lark_md":
                out.extend(self.markdown(text, self.images))
            elif tag in ("img", "image"):
                out.append(self.card_image(n))
            elif tag == "img_combination":
                mode = content(n.get("combination_mode") or n.get("combinationMode"))
                images = seq(n.get("img_list") or n.get("imgList"))[:min(9, self.left)]
                self.left -= len(images)
                out.append(node("image-grid", tone=mode, children=[self.card_image(property_of(obj(i))) for i in images]))
            elif tag == "list":
                out.extend(self.card_list(n.get("items"), depth))
            elif tag == "link":
                out.append(node("link", self.take(text), url=link_of(n)))
            elif tag == "at":
                users = obj(self.users.get(str(n.get("userID") or n.get("user_id"))))
                out.append(node("mention", self.take(text or content(users.get("content")) or content(users.get("name")) or "@")))
            elif tag == "collapsible_panel":
                head = property_of(obj(n.get("header")))
                out.append(node("disclosure", self.take(card_text(head.get("title"))),
                                children=children, expanded=n.get("expanded") is True,
                                expanded_title=self.take(card_text(head.get("expandedTitle") or head.get("expanded_title"))),
                                layout=content(head.get("iconPosition") or head.get("icon_position")),
                                **card_style(n)))
            elif tag == "interactive_container":
                disabled = bool(n.get("disabled")) or self.sender_cannot_click
                url = link_of(n) if not disabled else ""
                kind_t, target = self._action_target(action_id(n)) if not disabled and not url else ("", "")
                out.append(node("panel", children=children, url=url or (target if kind_t == "url" else ""),
                                action=target if kind_t == "action" else "", disabled=disabled,
                                layout=content(n.get("direction")), **card_style(n), **confirmation(n)))
            elif tag in ("button", "overflow"):
                if tag == "overflow":
                    opts = []
                    for o in seq(n.get("options"))[:20]:
                        oo = obj(o)
                        oaid = content(oo.get("option_action_id")) or action_id(oo) or action_id(n)
                        kind_t, target = self._action_target(oaid)
                        ourl = link_of(oo) or (target if kind_t == "url" else "")
                        oact = target if kind_t == "action" and not ourl else ""
                        opts.append({k: v for k, v in dict(
                            text=card_text(oo.get("text")) or content(oo.get("value")),
                            value=content(oo.get("value")), url=ourl, action=oact, disabled=bool(oo.get("disabled")),
                        ).items() if v})
                    out.append(node("overflow", options=opts, disabled=bool(n.get("disabled")) or self.sender_cannot_click,
                                    **confirmation(n)))
                else:
                    disabled = bool(n.get("disabled")) or self.sender_cannot_click
                    url = "" if disabled else link_of(n)
                    aid = action_id(n)
                    kind_t, target = ("", "") if disabled or url else self._action_target(aid)
                    if kind_t == "url":
                        url = target
                    action = target if kind_t == "action" else ""
                    fname = "submit" if n.get("form_action_type") == "submit" else ""
                    out.append(node("button", self.take(text), url=url, action=action, name=fname, tone=content(n.get("type")),
                                    layout=content(obj(n.get("widthValue")).get("value") or n.get("width")),
                                    disabled=disabled or (not url and not action), **confirmation(n)))
            elif tag in ("select_static", "select_person"):
                ph = card_text(n.get("placeholder")) or ("选择成员" if tag == "select_person" else "请选择")
                if tag == "select_person":
                    out.append(node("select", placeholder=ph, tone="person", disabled=True))
                else:
                    aid = action_id(n)
                    kind_t, target = self._action_target(aid)
                    action = target if kind_t == "action" and not n.get("disabled") else ""
                    opts = [{"text": self.take(card_text(obj(o).get("text")) or content(obj(o).get("value"))),
                             "value": content(obj(o).get("value")), "disabled": bool(obj(o).get("disabled"))}
                            for o in seq(n.get("options"))[:50]]
                    initial = content(n.get("initial_option"))
                    index = n.get("initialIndex")
                    if not initial and type(index) is int and 0 <= index < len(opts):
                        initial = opts[index]["value"]
                    out.append(node("select", placeholder=self.take(ph), value=initial,
                                    name=content(n.get("name")), action=action, options=opts,
                                    disabled=bool(n.get("disabled")) or not action, **confirmation(n)))
            elif tag in ("date_picker", "picker_time", "picker_datetime"):
                pkind = {"date_picker": "date", "picker_time": "time", "picker_datetime": "datetime"}[tag]
                aid = action_id(n)
                kind_t, target = self._action_target(aid)
                action = target if kind_t == "action" and not n.get("disabled") else ""
                init = content(n.get("initial_date") or n.get("initialDate") or n.get("initial_time") or n.get("initialTime")
                               or n.get("initial_datetime") or n.get("initialDatetime"))
                out.append(node(pkind, placeholder=content(n.get("placeholder")), value=init,
                                name=content(n.get("name")), action=action, disabled=bool(n.get("disabled")) or not action,
                                **confirmation(n)))
            elif tag == "input":
                out.append(node("input", text=content(n.get("label")), placeholder=content(n.get("placeholder")),
                                value=content(n.get("default_value")), name=content(n.get("name")),
                                disabled=bool(n.get("disabled"))))
            elif tag == "form":
                out.append(node("form", name=content(n.get("name")), children=children))
            elif tag in ("hr", "divider"):
                out.append(node("rule"))
            elif tag in ("column_set", "column", "action", "note"):
                weight = n.get("weight")
                width = content(obj(n.get("widthValue")).get("value") or n.get("width"))
                layout = content(n.get("flexMode") or n.get("flex_mode")) if tag == "column_set" else width
                out.append(node({"column_set": "columns", "column": "group", "action": "actions", "note": "note"}[tag],
                                children=children, layout=layout if layout in ("stretch", "flow", "auto", "weighted") else "",
                                weight=min(weight, 20) if width == "weighted" and type(weight) is int and weight > 0 else 0,
                                **card_style(n)))
            elif tag == "div":
                if text:
                    out.extend(self.card([obj(text_obj)], depth + 1) if obj(text_obj).get("tag") else [node("text", self.take(text))])
                fields = seq(n.get("fields"))
                if fields:
                    out.append(node("fields", children=self.card_fields(fields, depth)))
                if obj(n.get("extra")):
                    out.extend(self.card([n["extra"]], depth + 1))
                out.extend(children)
            else:
                if text or (tag == "plain_text" and isinstance(n.get("content"), str) and n["content"]):
                    marks = seq(obj(n.get("textStyle")).get("attributes"))
                    tone = " ".join(mark for mark in marks if mark in ("bold", "italic", "underline", "strike"))
                    raw = n.get("content")
                    text = raw[:TEXT_MOST] if tag == "plain_text" and isinstance(raw, str) else text
                    out.append(node("text", self.take(text), tone=tone))
                out.extend(children)
        return out

    def card_fields(self, fields, depth):
        result = []
        for value in fields[:VIEW_NODES]:
            field = obj(value)
            text = field.get("text")
            elements = self.card([text] if isinstance(text, dict) else [{"content": text}], depth + 1)
            if elements:
                result.append(node("field", children=elements, tone="short" if field.get("is_short") else ""))
        return result
