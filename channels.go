package main

// 消息通道：QQ 与微信接入。
//
// 不自己实现协议——Hermes 自带两个适配器，我们只负责：
//   1. 写 config.yaml（gateway.platforms.qq / .weixin）
//   2. 微信的扫码登录（腾讯 iLink Bot，个人号）
//   3. 把「谁被允许跟她说话」写进 chiyo 的 gateway_bindings
//
// 关于第 3 点：chiyo 的安全模型要求精确授权到具体 DM 会话
// （chiyo_bundle/hermes_plugin.py:allowed 比对
//   conversation_key in gateway_bindings[platform]，且必须含 ':dm:'）。
// 光配好 AppID 还不够，必须把那一条会话加进白名单，
// 否则 QQ/微信来的消息会被丢掉。界面上要能列出「待授权的会话」点一下加上。
//
// 注意：这里一律用占位符替换拼脚本，不用 fmt.Sprintf ——
// Python 里到处都是 %，走 Sprintf 会被当成格式化动词打烂（踩过）。

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type QQChannel struct {
	Enabled   bool   `json:"enabled"`
	AppID     string `json:"app_id"`
	HasSecret bool   `json:"has_secret"`
	Markdown  bool   `json:"markdown"`
}

type WeixinChannel struct {
	Enabled   bool   `json:"enabled"`
	AccountID string `json:"account_id"`
	HasToken  bool   `json:"has_token"`
	UserID    string `json:"user_id"`
}

type TelegramChannel struct {
	Enabled     bool   `json:"enabled"`
	HasToken    bool   `json:"has_token"`
	TokenMasked string `json:"token_masked"`
}

type Channels struct {
	QQ       QQChannel            `json:"qq"`
	Weixin   WeixinChannel        `json:"weixin"`
	Telegram TelegramChannel      `json:"telegram"`
	Bindings map[string][]string  `json:"bindings"`
	Error    string               `json:"error"`
}

// pyScriptWithInput 把参数序列化为 JSON + Base64（仅含 [A-Za-z0-9+/=]），
// 在 Python 端解码为字典 _IN，彻底杜绝任何引号、反斜杠、换行或特殊符号引发的代码注入。
func pyScriptWithInput(tpl string, input any) string {
	raw, err := json.Marshal(input)
	if err != nil {
		raw = []byte("{}")
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	return strings.ReplaceAll(tpl, "__NYAIRO_B64__", b64)
}

const chReadScript = `
import base64, json, os, glob
import yaml

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
p = str(_IN.get("cfg") or "")
cfg = {}
try:
    with open(p, "r", encoding="utf-8") as _f:
        cfg = yaml.safe_load(_f) or {}
except Exception as e:
    print(json.dumps({"error": "config.yaml 读不了：" + type(e).__name__}))
    raise SystemExit

gw = cfg.get("gateway") or {}
plats = gw.get("platforms") if isinstance(gw.get("platforms"), dict) else {}
plats = dict(plats or {})
for k in ("qqbot", "weixin", "telegram"):
    if k in gw and isinstance(gw[k], dict) and k not in plats:
        plats[k] = gw[k]

qq = plats.get("qqbot") or {}
qqx = qq.get("extra") or {}
wx = plats.get("weixin") or {}
wxx = wx.get("extra") or {}
tg = plats.get("telegram") or {}
tgx = tg.get("extra") or {}
tg_tok = str(tg.get("token") or tgx.get("token") or "").strip()
tg_mask = ""
if tg_tok:
    tg_mask = (tg_tok[:8] + "…" + tg_tok[-4:]) if len(tg_tok) > 14 else (tg_tok[:3] + "…")

home = os.path.dirname(p)
acct = None
acct_dir = os.path.join(home, "weixin", "accounts")
if os.path.isdir(acct_dir):
    files = [f for f in sorted(glob.glob(os.path.join(acct_dir, "*.json")))
             if "context-tokens" not in f]
    if files:
        try:
            with open(files[-1], "r", encoding="utf-8") as _af:
                acct = json.load(_af)
        except Exception:
            acct = None

bindings = {}
try:
    with open(os.path.join(home, "chiyo", "config.json"), "r", encoding="utf-8") as _cf:
        cc = json.load(_cf)
    bindings = cc.get("gateway_bindings") or {}
except Exception:
    pass

print(json.dumps({
    "qq": {
        "enabled": bool(qq.get("enabled")),
        "app_id": str(qqx.get("app_id") or ""),
        "has_secret": bool(str(qqx.get("client_secret") or "")),
        "markdown": bool(qqx.get("markdown_support") or False),
    },
    "weixin": {
        "enabled": bool(wx.get("enabled")),
        "account_id": str(wxx.get("account_id") or wx.get("account_id") or (acct or {}).get("account_id") or ""),
        "has_token": bool(str(wxx.get("token") or wx.get("token") or (acct or {}).get("token") or "")),
        "user_id": str((acct or {}).get("user_id") or ""),
    },
    "telegram": {
        "enabled": bool(tg.get("enabled")),
        "has_token": bool(tg_tok),
        "token_masked": tg_mask,
    },
    "accounts": len(glob.glob(os.path.join(acct_dir, "*.json"))) if os.path.isdir(acct_dir) else 0,
    "bindings": bindings,
}, ensure_ascii=False))
`

// ReadChannels 读当前接入状态。
func (c Config) ReadChannels() Channels {
	out := Channels{Bindings: map[string][]string{}}
	script := pyScriptWithInput(chReadScript, map[string]any{
		"cfg": c.Profile + "/config.yaml",
	})

	res, err := pyExec(c, script, 20*time.Second)
	if err != nil {
		out.Error = shortErr(err)
		return out
	}
	var doc struct {
		QQ       QQChannel           `json:"qq"`
		Weixin   WeixinChannel       `json:"weixin"`
		Telegram TelegramChannel     `json:"telegram"`
		Bindings map[string][]string `json:"bindings"`
		Error    string              `json:"error"`
	}
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		out.Error = "解析失败：" + truncate(res, 120)
		return out
	}
	out.QQ = doc.QQ
	out.Weixin = doc.Weixin
	out.Telegram = doc.Telegram
	if doc.Bindings != nil {
		out.Bindings = doc.Bindings
	}
	out.Error = doc.Error
	return out
}

const chWriteScript = `
import base64, json, os
import yaml

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
p = str(_IN["cfg"])
cfg = {}
if os.path.isfile(p):
    with open(p, "r", encoding="utf-8") as _f:
        cfg = yaml.safe_load(_f) or {}
gw = cfg.setdefault("gateway", {})
plats = gw.setdefault("platforms", {})

PLAT = str(_IN["plat"])
block = dict(plats.get(PLAT) or {})
extra = dict(block.get("extra") or {})

for k, v in (_IN.get("extra") or {}).items():
    if k and v:
        extra[str(k)] = str(v)

block["enabled"] = bool(_IN.get("enabled"))
block["extra"] = extra
plats[PLAT] = block
gw["platforms"] = plats
cfg["gateway"] = gw

tmp = p + ".tmp"
with open(tmp, "w", encoding="utf-8") as f:
    yaml.safe_dump(cfg, f, allow_unicode=True, sort_keys=False)
os.chmod(tmp, 0o600)
os.replace(tmp, p)
print("ok")
`

var allowedChannelPlatforms = map[string]bool{
	"qqbot":    true,
	"weixin":   true,
	"telegram": true,
}

func (c Config) writeChannel(platform string, enabled bool, extra map[string]string) error {
	if !allowedChannelPlatforms[platform] {
		return errors.New("不支持的通道类型")
	}
	script := pyScriptWithInput(chWriteScript, map[string]any{
		"cfg":     c.Profile + "/config.yaml",
		"plat":    platform,
		"enabled": enabled,
		"extra":   extra,
	})
	out, err := pyExec(c, script, 20*time.Second)
	if err != nil || !strings.Contains(out, "ok") {
		return errors.New("写入失败：" + shortErr(err))
	}
	return nil
}

// SaveQQ 写 QQ 官方机器人配置（AppID + AppSecret）。
func (c Config) SaveQQ(enabled bool, appID, appSecret string, markdown bool) error {
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	if strings.ContainsAny(appID, "\r\n\x00") || strings.ContainsAny(appSecret, "\r\n\x00") {
		return errors.New("QQ 凭据含非法控制字符")
	}
	extra := map[string]string{}
	if appID != "" {
		extra["app_id"] = appID
	}
	if appSecret != "" {
		extra["client_secret"] = appSecret
	}
	if markdown {
		extra["markdown_support"] = "1"
	}
	return c.writeChannel("qqbot", enabled, extra)
}

// SaveWeixin 启用/停用微信（凭据由扫码登录写入账号文件）。
func (c Config) SaveWeixin(enabled bool, accountID string) error {
	accountID = strings.TrimSpace(accountID)
	if strings.ContainsAny(accountID, "\r\n\x00") {
		return errors.New("微信账号标识含非法字符")
	}
	extra := map[string]string{}
	if accountID != "" {
		extra["account_id"] = accountID
	}
	return c.writeChannel("weixin", enabled, extra)
}

const chWriteTelegramScript = `
import base64, json, os
import yaml

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
p = str(_IN["cfg"])
cfg = {}
if os.path.isfile(p):
    with open(p, "r", encoding="utf-8") as _f:
        cfg = yaml.safe_load(_f) or {}
gw = cfg.setdefault("gateway", {})
plats = gw.setdefault("platforms", {})

block = dict(plats.get("telegram") or {})
tok = str(_IN.get("token") or "").strip()
if tok:
    block["token"] = tok
block["enabled"] = bool(_IN.get("enabled"))
plats["telegram"] = block
gw["platforms"] = plats
cfg["gateway"] = gw

tmp = p + ".tmp"
with open(tmp, "w", encoding="utf-8") as f:
    yaml.safe_dump(cfg, f, allow_unicode=True, sort_keys=False)
os.chmod(tmp, 0o600)
os.replace(tmp, p)
print("ok")
`

// SaveTelegram 保存 Telegram Bot 配置（Hermes PlatformConfig 读取顶层 token 字段）。
func (c Config) SaveTelegram(enabled bool, token string) error {
	token = strings.TrimSpace(token)
	if strings.ContainsAny(token, "\r\n\"'\\\x00") {
		return errors.New("Bot Token 含非法字符")
	}
	script := pyScriptWithInput(chWriteTelegramScript, map[string]any{
		"cfg":     c.Profile + "/config.yaml",
		"enabled": enabled,
		"token":   token,
	})
	out, err := pyExec(c, script, 20*time.Second)
	if err != nil || !strings.Contains(out, "ok") {
		return errors.New("写入失败：" + shortErr(err))
	}
	return nil
}

// ── 微信扫码登录 ────────────────────────────────────────────────
//
// 复用 Hermes 自己的 iLink Bot 流程：_fetch_qr 取二维码、
// get_qrcode_status 轮询、confirmed 后 save_weixin_account 落盘。
//
// 二维码不打印 ASCII，而是把它内部的模块矩阵交给界面画 SVG：
// 不依赖 PIL，缩放也清晰。

type WeixinQR struct {
	OK     bool     `json:"ok"`
	URL    string   `json:"url"`
	Token  string   `json:"token"`
	Size   int      `json:"size"`
	Matrix []string `json:"matrix"`
	Error  string   `json:"error"`
}

const wxQRStartScript = `
import base64, json, sys, asyncio, os
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
sys.path.insert(0, str(_IN["root"]))
sys.path.insert(0, str(_IN["hermes"]))
os.environ.setdefault("HERMES_HOME", str(_IN["home"]))

async def main():
    from gateway.platforms import weixin
    async with weixin._new_session() as s:
        value, url = await weixin._fetch_qr(s, "3")
    if not value:
        print(json.dumps({"ok": False, "error": "取二维码失败"}))
        return
    payload = url or value
    try:
        import qrcode
        q = qrcode.QRCode(border=2)
        q.add_data(payload)
        q.make(fit=True)
        m = q.get_matrix()
        matrix = ["".join("1" if c else "0" for c in row) for row in m]
    except Exception as e:
        print(json.dumps({"ok": True, "token": value, "url": payload,
                          "error": "二维码渲染失败：" + str(e)}))
        return
    print(json.dumps({"ok": True, "token": value, "url": payload,
                      "size": len(matrix), "matrix": matrix}))

asyncio.run(main())
`

// WeixinQRStart 取一张登录二维码。
func (c Config) WeixinQRStart() WeixinQR {
	out := WeixinQR{}
	script := pyScriptWithInput(wxQRStartScript, map[string]any{
		"root":   c.Root,
		"hermes": c.Root + "/vendor/hermes",
		"home":   c.Profile,
	})

	res, err := pyExec(c, script, 40*time.Second)
	if err != nil {
		out.Error = shortErr(err)
		return out
	}
	if err := json.Unmarshal([]byte(res), &out); err != nil {
		out.Error = "解析失败：" + truncate(res, 160)
	}
	return out
}

type WeixinQRState struct {
	Phase     string `json:"phase"` // wait / scaned / confirmed / expired / error
	AccountID string `json:"account_id"`
	Error     string `json:"error"`
}

const wxQRPollScript = `
import base64, json, sys, asyncio, os, urllib.parse
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
sys.path.insert(0, str(_IN["root"]))
sys.path.insert(0, str(_IN["hermes"]))
HOME = str(_IN["home"])
os.environ.setdefault("HERMES_HOME", HOME)
TOKEN = str(_IN["token"])

async def main():
    from gateway.platforms import weixin
    async with weixin._new_session() as s:
        r = await weixin._api_get(
            s, base_url=weixin.ILINK_BASE_URL,
            endpoint=weixin.EP_GET_QR_STATUS + "?qrcode=" + urllib.parse.quote(TOKEN, safe=""),
            timeout_ms=weixin.QR_TIMEOUT_MS)
    st = str(r.get("status") or "wait")
    if st == "confirmed":
        creds = {
            "account_id": str(r.get("ilink_bot_id") or ""),
            "token": str(r.get("bot_token") or ""),
            "base_url": str(r.get("baseurl") or weixin.ILINK_BASE_URL),
            "user_id": str(r.get("ilink_user_id") or ""),
        }
        if not creds["account_id"] or not creds["token"]:
            print(json.dumps({"phase": "error", "error": "确认了但凭据不完整"}))
            return
        weixin.save_weixin_account(HOME, **creds)
        print(json.dumps({"phase": "confirmed", "account_id": creds["account_id"]}))
        return
    print(json.dumps({"phase": st}))

asyncio.run(main())
`

// WeixinQRPoll 查扫码状态；确认后自动落盘账号。
func (c Config) WeixinQRPoll(token string) WeixinQRState {
	out := WeixinQRState{Phase: "wait"}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 512 || strings.ContainsAny(token, "\r\n\x00") {
		out.Phase = "error"
		out.Error = "无效的二维码 token"
		return out
	}
	script := pyScriptWithInput(wxQRPollScript, map[string]any{
		"root":   c.Root,
		"hermes": c.Root + "/vendor/hermes",
		"home":   c.Profile,
		"token":  token,
	})

	res, err := pyExec(c, script, 45*time.Second)
	if err != nil {
		out.Phase = "error"
		out.Error = shortErr(err)
		return out
	}
	if err := json.Unmarshal([]byte(res), &out); err != nil {
		out.Phase = "error"
		out.Error = "解析失败：" + truncate(res, 160)
	}
	return out
}

// ── 授权会话（chiyo gateway_bindings）──────────────────────────────

const chBindScript = `
import base64, json, os
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
p = str(_IN["cfg"])
try:
    with open(p, "r", encoding="utf-8") as _f:
        cfg = json.load(_f)
except Exception:
    cfg = {}
b = cfg.get("gateway_bindings") or {}
plat = str(_IN["plat"])
key = str(_IN["key"])
remove = bool(_IN.get("remove"))

lst = list(b.get(plat) or [])
if remove:
    lst = [x for x in lst if x != key]
else:
    if key and key not in lst:
        lst.append(key)
b[plat] = lst
cfg["gateway_bindings"] = b

tmp = p + ".tmp"
with open(tmp, "w", encoding="utf8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
os.chmod(tmp, 0o600)
os.replace(tmp, p)
print("ok")
`

var validBindingKeyRe = regexp.MustCompile(`^(?:agent:[A-Za-z0-9_-]+:)?(?:qqbot|weixin|telegram):dm:[A-Za-z0-9_:@.\-]+$`)

func (c Config) setBinding(platform, key string, remove bool) error {
	platform = strings.TrimSpace(platform)
	key = strings.TrimSpace(key)
	if !allowedChannelPlatforms[platform] {
		return errors.New("不支持的通道平台")
	}
	if !remove && key == "" {
		return errors.New("缺少会话键")
	}
	if key != "" && !validBindingKeyRe.MatchString(key) {
		return errors.New("会话键格式无效（必须是精确的 DM 会话键）")
	}
	script := pyScriptWithInput(chBindScript, map[string]any{
		"cfg":    c.Profile + "/chiyo/config.json",
		"plat":   platform,
		"key":    key,
		"remove": remove,
	})
	out, err := pyExec(c, script, 20*time.Second)
	if err != nil || !strings.Contains(out, "ok") {
		return errors.New("写入失败：" + shortErr(err))
	}
	return nil
}

// ── 发现待授权的会话 ──────────────────────────────────────────
//
// chiyo 只认精确的 DM 会话键，而那个键要等真的有人发消息才知道。
// 从网关日志里把它捞出来，界面上列给使用者点「允许」。

type DiscoveredSession struct {
	Platform string `json:"platform"`
	Key      string `json:"key"`
	Allowed  bool   `json:"allowed"`
}

// ── 从网关日志读通道健康状态 ──
//
// 网关日志在 Windows 侧（%LOCALAPPDATA%\nyairo\gateway.log），
// 直接读文件，不用绕 WSL。这是使用者最需要看到的真实反馈：
// 连上了，还是被腾讯/微信拒了、为什么。

// ChannelStatus 最近一次连接结果。
type ChannelStatus struct {
	Platform string `json:"platform"`
	OK       bool   `json:"ok"`
	Line     string `json:"line"`
}

// ReadChannelHealth 扫网关日志尾部，取每个平台最后一次连接结果。
func ReadChannelHealth() map[string]ChannelStatus {
	out := map[string]ChannelStatus{}
	path := filepath.Join(appDataDir(), "gateway.log")
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()

	// 只读尾部 256KB，日志可能很大
	if st, err := f.Stat(); err == nil && st.Size() > 256*1024 {
		_, _ = f.Seek(st.Size()-256*1024, io.SeekStart)
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scan.Scan() {
		line := scan.Text()
		var plat string
		switch {
		case strings.Contains(line, "qqbot"):
			plat = "qqbot"
		case strings.Contains(line, "weixin"):
			plat = "weixin"
		case strings.Contains(line, "telegram"):
			plat = "telegram"
		default:
			continue
		}
		low := strings.ToLower(line)
		bad := strings.Contains(low, "failed") || strings.Contains(low, "error") ||
			strings.Contains(line, "✗") || strings.Contains(low, "traceback")
		good := strings.Contains(low, "connected") || strings.Contains(line, "✓")
		if !bad && !good {
			continue
		}
		out[plat] = ChannelStatus{Platform: plat, OK: !bad, Line: trimLogLine(line)}
	}
	return out
}

// trimLogLine 去掉 "2026-10-21 23:08:12,154 WARNING gateway.run: " 这种前缀，
// 只留人能读的那半句。
var logPrefixRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}[,.]\d+\s+\w+\s+[\w.]+\s*:\s*`)

func trimLogLine(s string) string {
	s = logPrefixRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "✗"))
	s = strings.TrimSpace(strings.TrimPrefix(s, "✓"))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}


// DiscoverSessions 从网关日志里找出出现过的 DM 会话键。
//
// chiyo 只认精确到会话的授权，而那个键要等真有人发消息才知道。
// 日志在 Windows 侧，直接读，不用绕 WSL。
func (c Config) DiscoverSessions() []DiscoveredSession {
	ch := c.ReadChannels()

	path := filepath.Join(appDataDir(), "gateway.log")
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 512*1024 {
		_, _ = f.Seek(st.Size()-512*1024, io.SeekStart)
	}

	pat := regexp.MustCompile(`(?:agent:[A-Za-z0-9_-]+:)?(?:qqbot|weixin|telegram):dm:[A-Za-z0-9_:@.\-]+`)
	seen := map[string]bool{}
	var order []string

	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scan.Scan() {
		for _, k := range pat.FindAllString(scan.Text(), -1) {
			if !seen[k] {
				seen[k] = true
				order = append(order, k)
			}
		}
	}

	out := make([]DiscoveredSession, 0, len(order))
	for _, k := range order {
		plat := "weixin"
		if strings.Contains(k, "qqbot:") {
			plat = "qqbot"
		} else if strings.Contains(k, "telegram:") {
			plat = "telegram"
		}
		allowed := false
		for _, b := range ch.Bindings[plat] {
			if b == k {
				allowed = true
				break
			}
		}
		out = append(out, DiscoveredSession{Platform: plat, Key: k, Allowed: allowed})
	}
	return out
}
func (c Config) AddBinding(platform, key string) error    { return c.setBinding(platform, key, false) }
func (c Config) RemoveBinding(platform, key string) error { return c.setBinding(platform, key, true) }

var _ = fmt.Sprintf