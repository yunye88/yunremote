package com.yunremote.controller;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Typeface;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.List;
import java.util.Locale;

/**
 * 设备页（原生，不走网页）：
 * 上方是这台电脑的身份——地址、访问码、在线状态；
 * 中间是三个动作——桌面控制、只看画面、操作记录；
 * 下方是这台设备的操作记录，全部记在手机本地。
 */
public class DeviceActivity extends Activity {

    private boolean dark;
    private Device dev;
    private TextView statusText;
    private View statusDot;
    private TextView codeText;
    private boolean codeShown = false;
    private LinearLayout logBox;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        dev = find();
        if (dev == null) {
            Ui.toast(this, "这台设备已经不在列表里");
            finish();
            return;
        }
        build();
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (dev != null) {
            paintLogs();
            probe();
        }
    }

    private Device find() {
        String host = getIntent().getStringExtra("host");
        int port = getIntent().getIntExtra("port", LanScanner.PORT);
        if (host == null) return null;
        List<Device> list = Store.devices(this);
        for (Device d : list) {
            if (d.host.equals(host) && d.port == port) return d;
        }
        return null;
    }

    // ---------------- 界面 ----------------

    private void build() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        sc.setFillViewport(true);

        LinearLayout col = Ui.column(this);
        int p = Ui.dp(this, 18);
        col.setPadding(p, Ui.dp(this, 12), p, Ui.dp(this, 30));
        sc.addView(col, new ScrollView.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT));

        col.addView(header());
        Ui.spacer(col, Ui.dp(this, 14));
        col.addView(identityCard());
        Ui.spacer(col, Ui.dp(this, 14));
        col.addView(actions());
        Ui.spacer(col, Ui.dp(this, 18));

        LinearLayout logHead = Ui.row(this);
        logHead.addView(Ui.label(this, "操作记录", 15f, Ui.text(dark), true),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        TextView clear = Ui.label(this, "清空", 12.5f, Ui.ACCENT, false);
        clear.setClickable(true);
        clear.setPadding(Ui.dp(this, 8), Ui.dp(this, 4), 0, Ui.dp(this, 4));
        clear.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                Store.clearLogs(DeviceActivity.this, dev.key());
                paintLogs();
            }
        });
        logHead.addView(clear);
        col.addView(logHead);

        logBox = Ui.column(this);
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        llp.topMargin = Ui.dp(this, 10);
        col.addView(logBox, llp);

        Ui.spacer(col, Ui.dp(this, 22));
        TextView del = Ui.label(this, "删除这台设备", 13.5f, Ui.DANGER, false);
        del.setGravity(Gravity.CENTER);
        del.setPadding(0, Ui.dp(this, 14), 0, Ui.dp(this, 14));
        del.setClickable(true);
        del.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                Ui.confirm(DeviceActivity.this, "删除这台设备",
                        "只从手机里删掉这条记录，电脑那边不受影响。", "删除", true,
                        new Runnable() {
                            public void run() {
                                Store.clearLogs(DeviceActivity.this, dev.key());
                                Store.remove(DeviceActivity.this, dev);
                                finish();
                            }
                        });
            }
        });
        col.addView(del);

        setContentView(sc);
        paintLogs();
        probe();
    }

    private View header() {
        LinearLayout row = Ui.row(this);
        TextView back = Ui.label(this, "‹ 返回", 14f, Ui.ACCENT, false);
        back.setPadding(0, Ui.dp(this, 8), Ui.dp(this, 8), Ui.dp(this, 8));
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        row.addView(back, new LinearLayout.LayoutParams(Ui.dp(this, 84),
                ViewGroup.LayoutParams.WRAP_CONTENT));
        TextView title = Ui.label(this, dev.name, 16.5f, Ui.text(dark), true);
        title.setGravity(Gravity.CENTER);
        title.setSingleLine(true);
        row.addView(title, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        TextView refresh = Ui.label(this, "刷新", 13f, Ui.ACCENT, false);
        refresh.setGravity(Gravity.END);
        refresh.setPadding(Ui.dp(this, 8), Ui.dp(this, 8), 0, Ui.dp(this, 8));
        refresh.setClickable(true);
        refresh.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                statusText.setText("检测中…");
                statusText.setTextColor(Ui.sub(dark));
                probe();
            }
        });
        row.addView(refresh, new LinearLayout.LayoutParams(Ui.dp(this, 84),
                ViewGroup.LayoutParams.WRAP_CONTENT));
        return row;
    }

    /** 身份卡：地址、访问码、在线状态都摊在这儿。 */
    private View identityCard() {
        LinearLayout card = Ui.cardView(this, dark);

        LinearLayout top = Ui.row(this);
        statusDot = Ui.dot(this, false);
        top.addView(statusDot);
        TextView st = Ui.label(this, "检测中…", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.leftMargin = Ui.dp(this, 7);
        top.addView(st, slp);
        statusText = st;
        card.addView(top);

        TextView name = Ui.label(this, dev.name, 20f, Ui.text(dark), true);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.topMargin = Ui.dp(this, 10);
        card.addView(name, nlp);

        TextView addr = Ui.label(this, dev.addr(), 12.5f, Ui.sub(dark), false);
        addr.setTypeface(Typeface.MONOSPACE);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.topMargin = Ui.dp(this, 6);
        card.addView(addr, alp);

        Ui.spacer(card, Ui.dp(this, 16));
        LinearLayout codeRow = Ui.row(this);
        LinearLayout left = Ui.column(this);
        left.addView(Ui.label(this, "访问码", 11.5f, Ui.sub(dark), false));
        codeText = Ui.label(this, mask(dev.code), 26f, Ui.text(dark), true);
        codeText.setTypeface(Typeface.MONOSPACE);
        codeText.setLetterSpacing(0.08f);
        LinearLayout.LayoutParams clp2 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp2.topMargin = Ui.dp(this, 4);
        left.addView(codeText, clp2);
        codeRow.addView(left, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        TextView eye = Ui.pill(this, "显示");
        eye.setClickable(true);
        eye.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                codeShown = !codeShown;
                codeText.setText(mask(dev.code));
                ((TextView) v).setText(codeShown ? "隐藏" : "显示");
            }
        });
        codeRow.addView(eye);
        card.addView(codeRow);

        TextView hint = Ui.label(this, "访问码是电脑端「概览」里那六位；对端换了码，在这里重新添加一次就行。",
                11.5f, Ui.sub(dark), false);
        hint.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams hlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        hlp.topMargin = Ui.dp(this, 12);
        card.addView(hint, hlp);
        return card;
    }

    private View actions() {
        LinearLayout card = Ui.cardView(this, dark);
        card.addView(Ui.label(this, "操作", 15f, Ui.text(dark), true));
        TextView note = Ui.label(this, "画面直接走你自己的通道；「只看画面」不发送键鼠，适合把手机当监视器。",
                11.5f, Ui.sub(dark), false);
        note.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.topMargin = Ui.dp(this, 6);
        card.addView(note, nlp);

        TextView control = Ui.primaryButton(this, "桌面控制");
        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp.topMargin = Ui.dp(this, 14);
        control.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startRemote(true);
            }
        });
        card.addView(control, clp);

        TextView view = Ui.ghostButton(this, "只看画面");
        LinearLayout.LayoutParams vlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        vlp.topMargin = Ui.dp(this, 10);
        view.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startRemote(false);
            }
        });
        card.addView(view, vlp);

        LinearLayout extra = Ui.row(this);
        LinearLayout.LayoutParams elp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        elp.topMargin = Ui.dp(this, 10);
        TextView term = Ui.ghostButton(this, "远程终端");
        term.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                TerminalActivity.open(DeviceActivity.this, dev.host, dev.port, dev.code, dev.name);
            }
        });
        extra.addView(term, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        TextView files = Ui.ghostButton(this, "远程文件");
        LinearLayout.LayoutParams flp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        flp.leftMargin = Ui.dp(this, 10);
        files.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                FileActivity.open(DeviceActivity.this, dev.host, dev.port, dev.code, dev.name);
            }
        });
        extra.addView(files, flp);
        TextView clip = Ui.ghostButton(this, "剪贴板");
        LinearLayout.LayoutParams clipLp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        clipLp.leftMargin = Ui.dp(this, 10);
        clip.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                showClip();
            }
        });
        extra.addView(clip, clipLp);
        card.addView(extra, elp);
        return card;
    }

    // ---------------- 状态与记录 ----------------

    private void probe() {
        new Thread(new Runnable() {
            public void run() {
                final LanScanner.Found f = LanScanner.ping(dev.host, dev.port);
                runOnUiThread(new Runnable() {
                    public void run() {
                        if (statusText == null) return;
                        if (f == null) {
                            statusText.setText("不在线");
                            statusText.setTextColor(Ui.sub(dark));
                            Ui.paintDot(statusDot, false);
                        } else {
                            String ver = f.version.isEmpty() ? "" : " · v" + f.version;
                            statusText.setText("在线" + ver);
                            statusText.setTextColor(0xFF34C759);
                            Ui.paintDot(statusDot, true);
                        }
                    }
                });
            }
        }, "dev-probe").start();
    }

    private void paintLogs() {
        if (logBox == null) return;
        logBox.removeAllViews();
        JSONArray logs = Store.logs(this, dev.key());
        if (logs.length() == 0) {
            LinearLayout card = Ui.cardView(this, dark);
            card.addView(Ui.label(this, "还没有记录", 13.5f, Ui.text(dark), true));
            TextView s = Ui.label(this, "控制或观看一次，这里就会留下时间和结果。", 11.5f, Ui.sub(dark), false);
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            slp.topMargin = Ui.dp(this, 6);
            card.addView(s, slp);
            logBox.addView(card);
            return;
        }
        LinearLayout card = Ui.cardView(this, dark);
        SimpleDateFormat fmt = new SimpleDateFormat("MM-dd HH:mm", Locale.CHINA);
        for (int i = 0; i < logs.length(); i++) {
            JSONObject o = logs.optJSONObject(i);
            if (o == null) continue;
            LinearLayout row = Ui.row(this);
            View dot = Ui.dot(this, true);
            dot.setAlpha(0.55f);
            row.addView(dot);
            TextView t = Ui.label(this, o.optString("t"), 13f, Ui.text(dark), false);
            LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
            tlp.leftMargin = Ui.dp(this, 9);
            row.addView(t, tlp);
            String when = fmt.format(new Date(o.optLong("at", 0)));
            row.addView(Ui.label(this, when, 11f, Ui.sub(dark), false));
            LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            rlp.topMargin = Ui.dp(this, 10);
            card.addView(row, rlp);
        }
        logBox.addView(card);
    }

    // ---------------- 剪贴板 ----------------

    /** 剪贴板：本机 ↔ 对端一段纯文本，后端是 /api/clip/read|write。 */
    private void showClip() {
        final android.app.Dialog dlg = new android.app.Dialog(this);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 20), Ui.line(dark), 1));
        int p = Ui.dp(this, 18);
        box.setPadding(p, p, p, p);
        box.addView(Ui.label(this, "剪贴板", 17f, Ui.text(dark), true));
        TextView tip = Ui.label(this, "「发送」把手机剪贴板里的文字写进电脑；「取回」把电脑剪贴板拉到手机上。一行一段，超过 1 MB 请走「远程文件」。",
                11.5f, Ui.sub(dark), false);
        tip.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.topMargin = Ui.dp(this, 6);
        box.addView(tip, tlp);

        final TextView status = Ui.label(this, "", 11.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 10);
        box.addView(status, slp);

        TextView send = Ui.primaryButton(this, "发送手机剪贴板到电脑");
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = Ui.dp(this, 12);
        send.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String t = readClip();
                if (t == null || t.trim().length() == 0) {
                    status.setText("手机剪贴板里没有文字");
                    return;
                }
                status.setText("正在写入电脑…");
                String err = clipPost("write", t);
                status.setText(err == null ? ("已写到电脑（" + t.length() + " 字）") : ("失败：" + err));
            }
        });
        box.addView(send, blp);

        TextView get = Ui.ghostButton(this, "取回电脑剪贴板到手机");
        LinearLayout.LayoutParams glp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        glp.topMargin = Ui.dp(this, 10);
        get.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                status.setText("正在读电脑剪贴板…");
                final String text = clipRead();
                if (text == null) {
                    status.setText("读取失败：电脑端没回应");
                    return;
                }
                writeClip(text);
                status.setText(text.length() == 0 ? "电脑剪贴板是空的" : ("已放进手机剪贴板（" + text.length() + " 字）"));
            }
        });
        box.addView(get, glp);

        TextView close = Ui.ghostButton(this, "关闭");
        LinearLayout.LayoutParams clp2 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp2.topMargin = Ui.dp(this, 10);
        close.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
            }
        });
        box.addView(close, clp2);

        dlg.setContentView(box);
        dlg.show();
    }

    private String readClip() {
        try {
            android.content.ClipboardManager cm = (android.content.ClipboardManager)
                    getSystemService(CLIPBOARD_SERVICE);
            if (cm == null || !cm.hasPrimaryClip()) return null;
            android.content.ClipData cd = cm.getPrimaryClip();
            if (cd == null || cd.getItemCount() == 0) return null;
            CharSequence cs = cd.getItemAt(0).coerceToText(this);
            return cs == null ? null : cs.toString();
        } catch (Exception e) {
            return null;
        }
    }

    private void writeClip(String text) {
        try {
            android.content.ClipboardManager cm = (android.content.ClipboardManager)
                    getSystemService(CLIPBOARD_SERVICE);
            if (cm != null) cm.setPrimaryClip(android.content.ClipData.newPlainText("雲远程", text));
        } catch (Exception ignored) {
        }
    }

    /** 走电脑端的 /api/clip/*；返回 null 表示成功，否则是错误说明。 */
    private String clipPost(String op, String text) {
        java.net.HttpURLConnection c = null;
        try {
            String u = "http://" + dev.host + ":" + dev.port + "/api/clip/" + op
                    + "?code=" + java.net.URLEncoder.encode(dev.code == null ? "" : dev.code, "UTF-8");
            c = (java.net.HttpURLConnection) new java.net.URL(u).openConnection();
            c.setRequestMethod("POST");
            c.setConnectTimeout(6000);
            c.setReadTimeout(15000);
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/json");
            org.json.JSONObject body = new org.json.JSONObject();
            if (text != null) body.put("text", text);
            java.io.OutputStream os = c.getOutputStream();
            os.write(body.toString().getBytes("UTF-8"));
            os.close();
            java.io.InputStream in = c.getInputStream();
            java.io.ByteArrayOutputStream bo = new java.io.ByteArrayOutputStream();
            byte[] b = new byte[4096];
            int n;
            while ((n = in.read(b)) > 0) bo.write(b, 0, n);
            in.close();
            org.json.JSONObject o = new org.json.JSONObject(new String(bo.toByteArray(), "UTF-8"));
            return o.optBoolean("ok", false) ? null : o.optString("error", "对端没回应");
        } catch (Exception e) {
            return Net.human("http://" + dev.host + ":" + dev.port, e);
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private String clipRead() {
        java.net.HttpURLConnection c = null;
        try {
            String u = "http://" + dev.host + ":" + dev.port + "/api/clip/read"
                    + "?code=" + java.net.URLEncoder.encode(dev.code == null ? "" : dev.code, "UTF-8");
            c = (java.net.HttpURLConnection) new java.net.URL(u).openConnection();
            c.setRequestMethod("POST");
            c.setConnectTimeout(6000);
            c.setReadTimeout(15000);
            c.setDoOutput(true);
            c.getOutputStream().close();
            java.io.InputStream in = c.getInputStream();
            java.io.ByteArrayOutputStream bo = new java.io.ByteArrayOutputStream();
            byte[] b = new byte[4096];
            int n;
            while ((n = in.read(b)) > 0) bo.write(b, 0, n);
            in.close();
            org.json.JSONObject o = new org.json.JSONObject(new String(bo.toByteArray(), "UTF-8"));
            return o.optBoolean("ok", false) ? o.optString("text", "") : null;
        } catch (Exception e) {
            return null;
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private void startRemote(boolean input) {
        Store.addLog(this, dev.key(), input ? "桌面控制" : "只看画面");
        Intent i = new Intent(this, RemoteActivity.class);
        i.putExtra("host", dev.host);
        i.putExtra("port", dev.port);
        i.putExtra("code", dev.code);
        i.putExtra("name", dev.name);
        i.putExtra("input", input);
        startActivity(i);
        paintLogs();
    }

    private String mask(String code) {
        if (codeShown) return code == null || code.length() == 0 ? "未设置" : code;
        if (code == null || code.length() == 0) return "••••••";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < code.length(); i++) sb.append('•');
        return sb.toString();
    }
}
