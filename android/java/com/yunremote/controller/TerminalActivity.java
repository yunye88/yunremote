package com.yunremote.controller;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.style.ForegroundColorSpan;
import android.text.style.StyleSpan;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONObject;

import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.ByteBuffer;
import java.nio.CharBuffer;
import java.nio.charset.Charset;
import java.nio.charset.CharsetDecoder;
import java.nio.charset.CodingErrorAction;

/**
 * 远程终端（原生，不是 WebView）。
 *
 * <p>走电脑端的 /api/term/*：开一条会话、读 chunked 输出、把按键写回去。
 * 输出是带 ANSI 转义的字节流，这里自己解析成彩色文本——手机上装一个终端模拟器
 * 再嵌进来太重，行式终端（命令、编译输出、日志）够用。
 *
 * <p>电脑端拿不到伪终端时会降级成管道：没有回显、没有全屏程序，
 * 所以降级时这里自己做本地回显，看着才像在打字。
 */
public final class TerminalActivity extends Activity {

    private String host = "";
    private int port = 8899;
    private String code = "";
    private String devName = "";
    private boolean pipeMode = false;
    private volatile boolean alive = false;

    private TextView screen;
    private ScrollView scroller;
    private EditText input;
    private TextView modeLine;
    private SpannableStringBuilder buf = new SpannableStringBuilder();
    private int curColor = 0xFFE6EAF2;
    private boolean curBold = false;
    private final int maxChars = 160000;

    public static void open(Activity from, String host, int port, String code, String name) {
        Intent i = new Intent(from, TerminalActivity.class);
        i.putExtra("host", host);
        i.putExtra("port", port);
        i.putExtra("code", code == null ? "" : code);
        i.putExtra("name", name == null ? "" : name);
        from.startActivity(i);
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        host = getIntent().getStringExtra("host");
        port = getIntent().getIntExtra("port", 8899);
        code = getIntent().getStringExtra("code");
        devName = getIntent().getStringExtra("name");
        if (host == null) host = "";
        if (code == null) code = "";
        if (devName == null) devName = host;

        final boolean d = Ui.dark(this);
        Ui.systemBars(this, d);

        LinearLayout root = Ui.column(this);
        root.setBackgroundColor(Ui.bg(d));
        root.setPadding(Ui.dp(this, 14), Ui.dp(this, 8), Ui.dp(this, 14), Ui.dp(this, 12));

        // 顶栏
        LinearLayout top = Ui.row(this);
        TextView back = Ui.label(this, "‹ 返回", 14.5f, Ui.ACCENT, false);
        back.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 10));
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        top.addView(back);
        TextView title = Ui.label(this, "远程终端", 16f, Ui.text(d), true);
        top.addView(title);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.leftMargin = Ui.dp(this, 6);
        top.addView(Ui.label(this, devName, 12f, Ui.sub(d), false), tlp);
        View grow = new View(this);
        top.addView(grow, new LinearLayout.LayoutParams(0, 1, 1f));
        top.addView(smallBtn("A-", d, new Runnable() {
            public void run() {
                zoom(-1);
            }
        }));
        top.addView(smallBtn("A+", d, new Runnable() {
            public void run() {
                zoom(1);
            }
        }));
        top.addView(smallBtn("重开", d, new Runnable() {
            public void run() {
                closeSession();
                openSession();
            }
        }));
        root.addView(top);

        modeLine = Ui.label(this, "正在打开终端…", 11.5f, Ui.sub(d), false);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        mlp.topMargin = Ui.dp(this, 2);
        mlp.bottomMargin = Ui.dp(this, 6);
        root.addView(modeLine, mlp);

        // 画面
        screen = new TextView(this);
        screen.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f);
        screen.setTypeface(android.graphics.Typeface.MONOSPACE);
        screen.setTextColor(0xFFE6EAF2);
        screen.setBackground(Ui.round(0xFF0B0E13, Ui.dp(this, 14), Ui.line(d), 1));
        int p = Ui.dp(this, 12);
        screen.setPadding(p, p, p, p);
        screen.setTextIsSelectable(true);
        scroller = new ScrollView(this);
        scroller.setBackgroundColor(0xFF0B0E13);
        scroller.addView(screen, new ScrollView.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
        root.addView(scroller, slp);

        // 常用键
        LinearLayout keys = Ui.row(this);
        keys.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 6));
        keys.addView(keyBtn("Esc", "\u001b", d));
        keys.addView(keyBtn("Tab", "\t", d));
        keys.addView(keyBtn("Ctrl+C", "\u0003", d));
        keys.addView(keyBtn("↑", "\u001b[A", d));
        keys.addView(keyBtn("↓", "\u001b[B", d));
        keys.addView(keyBtn("←", "\u001b[D", d));
        keys.addView(keyBtn("→", "\u001b[C", d));
        root.addView(keys);

        // 输入行
        LinearLayout bar = Ui.row(this);
        input = new EditText(this);
        input.setHint("输入命令，回车发送");
        input.setHintTextColor(Ui.sub(d));
        input.setTextColor(Ui.text(d));
        input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f);
        input.setTypeface(android.graphics.Typeface.MONOSPACE);
        input.setBackground(Ui.round(Ui.field(d), Ui.dp(this, 12), Ui.line(d), 1));
        input.setPadding(Ui.dp(this, 12), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 10));
        input.setSingleLine(true);
        input.setImeOptions(EditorInfo.IME_ACTION_SEND);
        input.setOnEditorActionListener(new TextView.OnEditorActionListener() {
            public boolean onEditorAction(TextView v, int actionId, android.view.KeyEvent e) {
                String s = v.getText().toString();
                v.setText("");
                send(s + "\r\n");
                return true;
            }
        });
        bar.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        TextView send = Ui.primaryButton(this, "发送");
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.leftMargin = Ui.dp(this, 8);
        send.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String s = input.getText().toString();
                input.setText("");
                send(s + "\r\n");
            }
        });
        bar.addView(send, blp);
        root.addView(bar);

        setContentView(root);
        openSession();
    }

    private TextView smallBtn(String s, boolean d, final Runnable onTap) {
        TextView t = Ui.label(this, s, 12f, Ui.text(d), false);
        t.setPadding(Ui.dp(this, 9), Ui.dp(this, 6), Ui.dp(this, 9), Ui.dp(this, 6));
        t.setBackground(Ui.round(Ui.cardAlt(d), Ui.dp(this, 10), Ui.line(d), 1));
        t.setClickable(true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.leftMargin = Ui.dp(this, 6);
        t.setLayoutParams(lp);
        t.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                onTap.run();
            }
        });
        return t;
    }

    private TextView keyBtn(String label, final String bytes, boolean d) {
        TextView t = Ui.label(this, label, 12.5f, Ui.text(d), false);
        t.setGravity(Gravity.CENTER);
        t.setPadding(Ui.dp(this, 10), Ui.dp(this, 8), Ui.dp(this, 10), Ui.dp(this, 8));
        t.setBackground(Ui.round(Ui.cardAlt(d), Ui.dp(this, 10), Ui.line(d), 1));
        t.setClickable(true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.rightMargin = Ui.dp(this, 7);
        t.setLayoutParams(lp);
        t.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                send(bytes);
            }
        });
        return t;
    }

    private String base() {
        return "http://" + host + ":" + port;
    }

    private void openSession() {
        alive = false;
        if (modeLine != null) modeLine.setText("正在打开终端…");
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    String u = base() + "/api/term/open?code=" + URLEncoder.encode(code, "UTF-8")
                            + "&cols=90&rows=40";
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setRequestMethod("POST");
                    c.setConnectTimeout(8000);
                    c.setReadTimeout(15000);
                    c.setDoOutput(true);
                    c.getOutputStream().close();
                    int rc = c.getResponseCode();
                    InputStream in = rc >= 400 ? c.getErrorStream() : c.getInputStream();
                    String text = readAll(in);
                    JSONObject o = new JSONObject(text.length() == 0 ? "{}" : text);
                    final boolean ok = o.optBoolean("ok", false);
                    final String note = o.optString("note", "");
                    final String name = o.optString("name", "");
                    final boolean pipe = "pipe".equals(o.optString("mode", ""));
                    pipeMode = pipe;
                    Net.onMain(new Runnable() {
                        public void run() {
                            if (!ok) {
                                modeLine.setText("打不开：" + note);
                                return;
                            }
                            String s = pipe ? "管道终端（降级）" : "伪终端";
                            modeLine.setText(s + (note.length() > 0 ? " · " + note : ""));
                        }
                    });
                    if (!ok) return;
                    alive = true;
                    streamLoop();
                } catch (Exception e) {
                    final String m = Net.human(base(), e);
                    Net.onMain(new Runnable() {
                        public void run() {
                            modeLine.setText(m);
                        }
                    });
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "term-open").start();
    }

    /** 长连接读输出：chunked 字节流，增量 UTF-8 解码后喂给解析器。 */
    private void streamLoop() {
        HttpURLConnection c = null;
        try {
            String u = base() + "/api/term/stream?code=" + URLEncoder.encode(code, "UTF-8");
            c = (HttpURLConnection) new URL(u).openConnection();
            c.setConnectTimeout(8000);
            c.setReadTimeout(0);
            InputStream in = c.getInputStream();
            CharsetDecoder dec = Charset.forName("UTF-8").newDecoder()
                    .onMalformedInput(CodingErrorAction.REPLACE)
                    .onUnmappableCharacter(CodingErrorAction.REPLACE);
            byte[] raw = new byte[8192];
            int n;
            while (alive && (n = in.read(raw)) > 0) {
                ByteBuffer bb = ByteBuffer.wrap(raw, 0, n);
                CharBuffer cb = CharBuffer.allocate(n + 8);
                dec.decode(bb, cb, false);
                cb.flip();
                final String s = cb.toString();
                if (s.length() > 0) {
                    Net.onMain(new Runnable() {
                        public void run() {
                            ansi(s);
                        }
                    });
                }
            }
        } catch (Exception ignored) {
        } finally {
            alive = false;
            if (c != null) c.disconnect();
        }
    }

    private void send(final String s) {
        if (!alive || s == null || s.length() == 0) return;
        if (pipeMode) localEcho(s);
        final byte[] bs = s.getBytes(Charset.forName("UTF-8"));
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    String u = base() + "/api/term/input?code=" + URLEncoder.encode(code, "UTF-8");
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setRequestMethod("POST");
                    c.setConnectTimeout(6000);
                    c.setReadTimeout(8000);
                    c.setDoOutput(true);
                    c.setRequestProperty("Content-Type", "application/octet-stream");
                    OutputStream os = c.getOutputStream();
                    os.write(bs);
                    os.flush();
                    os.close();
                    c.getResponseCode();
                } catch (Exception ignored) {
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "term-in").start();
    }

    /** 管道模式没有回显：本地把键入的字画出来（含退格），否则像瞎打。 */
    private void localEcho(String s) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            if (ch == '\r') {
                append("\n", false);
            } else if (ch == '\u007f' || ch == '\b') {
                if (buf.length() > 0) buf.delete(buf.length() - 1, buf.length());
            } else if (ch == '\t') {
                sb.append("    ");
            } else if (ch >= ' ') {
                sb.append(ch);
            }
        }
        if (sb.length() > 0) append(sb.toString(), false);
        paint();
    }

    private void zoom(int delta) {
        float size = screen.getTextSize() / getResources().getDisplayMetrics().scaledDensity;
        size = Math.max(9f, Math.min(20f, size + delta));
        screen.setTextSize(TypedValue.COMPLEX_UNIT_SP, size);
    }

    // ---------- ANSI ----------

    /** 解析一段带转义的文本，追加到缓冲区。只做行式终端需要的那些序列。 */
    private void ansi(String s) {
        StringBuilder plain = new StringBuilder();
        int i = 0;
        while (i < s.length()) {
            char ch = s.charAt(i);
            if (ch == '\u001b') {
                if (plain.length() > 0) {
                    append(plain.toString(), false);
                    plain.setLength(0);
                }
                i++;
                if (i >= s.length()) break;
                char kind = s.charAt(i);
                if (kind == '[') {
                    int j = i + 1;
                    while (j < s.length() && (s.charAt(j) < '@' || s.charAt(j) > '~')) j++;
                    if (j >= s.length()) break;
                    String body = s.substring(i + 1, j);
                    char fin = s.charAt(j);
                    csi(body, fin);
                    i = j + 1;
                    continue;
                }
                if (kind == ']') {
                    // OSC（标题、超链接）整段吃掉
                    int j = i + 1;
                    while (j < s.length() && s.charAt(j) != '\u0007' && s.charAt(j) != '\u001b') j++;
                    i = Math.min(s.length(), j + (j < s.length() ? 1 : 0));
                    continue;
                }
                i++;
                continue;
            }
            if (ch == '\b') {
                if (plain.length() > 0) plain.setLength(plain.length() - 1);
                else if (buf.length() > 0) buf.delete(buf.length() - 1, buf.length());
                i++;
                continue;
            }
            if (ch == '\r') {
                // 行内回车（进度条那种）：回到行首，实际效果取最后一次内容，这里简单忽略
                i++;
                continue;
            }
            plain.append(ch);
            i++;
        }
        if (plain.length() > 0) append(plain.toString(), curBold);
        paint();
    }

    private void csi(String body, char fin) {
        int[] nums = nums(body);
        switch (fin) {
            case 'm':
                sgr(nums);
                break;
            case 'J':
                if (nums.length == 0 || nums[0] == 2 || nums[0] == 3) {
                    buf.clear();
                }
                break;
            case 'K':
                while (buf.length() > 0 && buf.charAt(buf.length() - 1) != '\n') {
                    buf.delete(buf.length() - 1, buf.length());
                }
                break;
            default:
                break;
        }
    }

    private int[] nums(String body) {
        if (body.length() == 0) return new int[0];
        String[] parts = body.split(";");
        int[] out = new int[parts.length];
        for (int i = 0; i < parts.length; i++) {
            try {
                out[i] = parts[i].length() == 0 ? 0 : Integer.parseInt(parts[i].trim());
            } catch (Exception e) {
                out[i] = 0;
            }
        }
        return out;
    }

    private void sgr(int[] ps) {
        if (ps.length == 0) {
            curColor = 0xFFE6EAF2;
            curBold = false;
            return;
        }
        for (int i = 0; i < ps.length; i++) {
            int p = ps[i];
            if (p == 0) {
                curColor = 0xFFE6EAF2;
                curBold = false;
            } else if (p == 1) {
                curBold = true;
            } else if (p == 22) {
                curBold = false;
            } else if (p >= 30 && p <= 37) {
                curColor = basic(p - 30);
            } else if (p == 39) {
                curColor = 0xFFE6EAF2;
            } else if (p >= 90 && p <= 97) {
                curColor = basicBright(p - 90);
            } else if (p == 38) {
                // 38;5;n 或 38;2;r;g;b
                if (i + 2 < ps.length && ps[i + 1] == 5) {
                    curColor = xterm(ps[i + 2]);
                    i += 2;
                } else if (i + 4 < ps.length && ps[i + 1] == 2) {
                    curColor = 0xFF000000 | (ps[i + 2] << 16) | (ps[i + 3] << 8) | ps[i + 4];
                    i += 4;
                }
            }
        }
    }

    private static int basic(int i) {
        int[] c = {0xFF2A2F3A, 0xFFE05C5C, 0xFF4FBF6A, 0xFFD8B24A, 0xFF4F8EF7, 0xFFC47AD6, 0xFF4FC3D0, 0xFFCFD6E4};
        return c[i < 0 || i > 7 ? 7 : i];
    }

    private static int basicBright(int i) {
        int[] c = {0xFF5A6272, 0xFFFF7B7B, 0xFF6EE08A, 0xFFF0CD6A, 0xFF7AA8FF, 0xFFE39CF0, 0xFF6FDFE8, 0xFFFFFFFF};
        return c[i < 0 || i > 7 ? 7 : i];
    }

    private static int xterm(int n) {
        if (n < 16) return n < 8 ? basic(n) : basicBright(n - 8);
        if (n < 232) {
            int i = n - 16;
            int r = i / 36, g = (i % 36) / 6, b = i % 6;
            return 0xFF000000 | (f(r) << 16) | (f(g) << 8) | f(b);
        }
        int v = 8 + (n - 232) * 10;
        return 0xFF000000 | (v << 16) | (v << 8) | v;
    }

    private static int f(int v) {
        return v == 0 ? 0 : 55 + v * 40;
    }

    private void append(String s, boolean bold) {
        int start = buf.length();
        buf.append(s);
        int end = buf.length();
        if (end > start) {
            buf.setSpan(new ForegroundColorSpan(curColor), start, end, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            if (bold) buf.setSpan(new StyleSpan(android.graphics.Typeface.BOLD), start, end, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        if (buf.length() > maxChars) {
            buf.delete(0, buf.length() - maxChars / 2);
        }
    }

    private void paint() {
        if (screen == null) return;
        screen.setText(buf);
        if (scroller != null) {
            scroller.post(new Runnable() {
                public void run() {
                    scroller.fullScroll(View.FOCUS_DOWN);
                }
            });
        }
    }

    private void closeSession() {
        alive = false;
        final String c0 = code;
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    String u = base() + "/api/term/close?code=" + URLEncoder.encode(c0, "UTF-8");
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setRequestMethod("POST");
                    c.setConnectTimeout(4000);
                    c.setReadTimeout(4000);
                    c.setDoOutput(true);
                    c.getOutputStream().close();
                    c.getResponseCode();
                } catch (Exception ignored) {
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "term-close").start();
    }

    private static String readAll(InputStream in) throws Exception {
        if (in == null) return "";
        java.io.ByteArrayOutputStream bo = new java.io.ByteArrayOutputStream();
        byte[] b = new byte[4096];
        int n;
        while ((n = in.read(b)) > 0) bo.write(b, 0, n);
        in.close();
        return new String(bo.toByteArray(), Charset.forName("UTF-8"));
    }

    @Override
    protected void onDestroy() {
        closeSession();
        super.onDestroy();
    }
}
