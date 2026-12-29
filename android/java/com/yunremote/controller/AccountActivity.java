package com.yunremote.controller;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/**
 * 账号：登录 / 注册 / 改密 / 用恢复码自助找回 / 换恢复码 / 退出。
 *
 * 账号库在自己家里的节点上（飞牛 NAS 里的 account 服务），手机只存地址和令牌，
 * 不存口令，也不上传任何设备清单。
 */
public class AccountActivity extends Activity {

    private boolean dark;
    private boolean gate;
    private LinearLayout col;
    private TextView status;
    private EditText urlField, userField, passField;
    private EditText regUser, regPass, regPass2;
    private EditText recUser, recCode, recPass, recPass2;
    private EditText pwOld, pwNew, pwNew2;
    private LinearLayout loginCard, meCard;
    private TextView meName, meRole, recShow;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        gate = getIntent().getBooleanExtra("gate", false);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        build();
    }

    /** 登录门模式下登录/注册成功就收工回首页；点「以后再说」也收工，但记住不再拦。 */
    private void leave(boolean ok) {
        if (ok) Store.setGateSkipped(this, false);
        setResult(ok ? RESULT_OK : RESULT_CANCELED);
        finish();
    }

    private void build() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        col = Ui.column(this);
        int p = Ui.dp(this, 18);
        col.setPadding(p, Ui.dp(this, 10), p, Ui.dp(this, 30));
        sc.addView(col);

        LinearLayout top = Ui.row(this);
        TextView back = Ui.label(this, gate ? "以后再说" : "‹ 返回", 14f, Ui.ACCENT, false);
        back.setPadding(0, Ui.dp(this, 8), Ui.dp(this, 8), Ui.dp(this, 8));
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                if (gate) {
                    Store.setGateSkipped(AccountActivity.this, true);
                    leave(false);
                    return;
                }
                finish();
            }
        });
        top.addView(back, new LinearLayout.LayoutParams(Ui.dp(this, 84), ViewGroup.LayoutParams.WRAP_CONTENT));
        TextView title = Ui.label(this, gate ? "登录雲远程" : "账号", 16f, Ui.text(dark), true);
        title.setGravity(Gravity.CENTER);
        top.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        top.addView(new View(this), new LinearLayout.LayoutParams(Ui.dp(this, 84), Ui.dp(this, 1)));
        col.addView(top);
        Ui.spacer(col, Ui.dp(this, 8));

        status = Ui.label(this, "", 13f, Ui.sub(dark), false);
        status.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.bottomMargin = Ui.dp(this, 4);
        col.addView(status, slp);

        // ---------- 节点地址 ----------
        col.addView(sectionTitle("节点地址"));
        LinearLayout nodeCard = Ui.cardView(this, dark);
        TextView nn = Ui.label(this, "账号服务地址", 14.5f, Ui.text(dark), true);
        nodeCard.addView(nn);
        TextView nh = Ui.label(this, "就是飞牛上那个账号服务的地址。内网一般填 http://192.168.0.21:8090；外网走子域名时端口是 8443，要 https://，填成 http://…:8443 会自动改成 https。",
                12f, Ui.sub(dark), false);
        nh.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams nhlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nhlp.topMargin = Ui.dp(this, 6);
        nodeCard.addView(nh, nhlp);
        urlField = field("http://192.168.0.21:8090", false);
        urlField.setText(Store.acctUrl(this));
        LinearLayout.LayoutParams uflp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        uflp.topMargin = Ui.dp(this, 12);
        nodeCard.addView(urlField, uflp);
        TextView saveUrl = Ui.ghostButton(this, "保存地址");
        LinearLayout.LayoutParams sulp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        sulp.topMargin = Ui.dp(this, 10);
        saveUrl.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String u = fixUrl(urlField.getText().toString());
                if (!u.startsWith("http://") && !u.startsWith("https://")) {
                    toast("地址要以 http:// 或 https:// 开头");
                    return;
                }
                Store.setAcctUrl(AccountActivity.this, u);
                urlField.setText(u);
                toast("地址已保存");
                paint();
            }
        });
        nodeCard.addView(saveUrl, sulp);
        col.addView(nodeCard);
        Ui.spacer(col, Ui.dp(this, 18));

        // ---------- 登录 / 当前账号 ----------
        col.addView(sectionTitle("登录"));

        loginCard = Ui.cardView(this, dark);
        loginCard.addView(Ui.label(this, "用账号口令进入", 14.5f, Ui.text(dark), true));
        userField = field("账号", false);
        passField = field("口令", true);
        LinearLayout.LayoutParams flp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        flp.topMargin = Ui.dp(this, 12);
        loginCard.addView(userField, flp);
        LinearLayout.LayoutParams flp2 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        flp2.topMargin = Ui.dp(this, 8);
        loginCard.addView(passField, flp2);
        TextView loginBtn = Ui.primaryButton(this, "登录");
        LinearLayout.LayoutParams lb = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lb.topMargin = Ui.dp(this, 12);
        loginBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                final String u = userField.getText().toString().trim();
                final String pw = passField.getText().toString();
                if (u.length() == 0 || pw.length() == 0) {
                    toast("账号和口令都要填");
                    return;
                }
                call("/api/login", json("username", u, "password", pw), null, new Done() {
                    public void ok(JSONObject r) {
                        Store.setAcct(AccountActivity.this, r.optString("token"),
                                r.optJSONObject("user") != null ? r.optJSONObject("user").optString("username") : u,
                                r.optJSONObject("user") != null ? r.optJSONObject("user").optString("role") : "user");
                        passField.setText("");
                        if (gate) {
                            Store.setGateSkipped(AccountActivity.this, false);
                            leave(true);
                            return;
                        }
                        info("已登录：" + Store.acctUser(AccountActivity.this));
                        paint();
                    }
                });
            }
        });
        loginCard.addView(loginBtn, lb);
        col.addView(loginCard);

        meCard = Ui.cardView(this, dark);
        LinearLayout meRow = Ui.row(this);
        meName = Ui.label(this, "—", 15f, Ui.text(dark), true);
        meRow.addView(meName, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        meRole = Ui.label(this, "", 12f, Ui.ACCENT, true);
        meRow.addView(meRole);
        meCard.addView(meRow);
        TextView meNote = Ui.label(this, "账号和设备目录都存在你自己的节点上，手机只留着这张令牌。", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams mnl = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        mnl.topMargin = Ui.dp(this, 8);
        meCard.addView(meNote, mnl);
        TextView logout = Ui.ghostButton(this, "退出登录");
        LinearLayout.LayoutParams lolp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lolp.topMargin = Ui.dp(this, 12);
        logout.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                call("/api/logout", json(), Store.acctToken(AccountActivity.this), new Done() {
                    public void ok(JSONObject r) {
                        Store.clearAcct(AccountActivity.this);
                        Store.setGateSkipped(AccountActivity.this, false);
                        // 退出登录就整栈回到登录首屏，别让旧的主页停在后面
                        Intent i = new Intent(AccountActivity.this, LoginActivity.class);
                        i.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK);
                        startActivity(i);
                        finish();
                    }
                });
            }
        });
        meCard.addView(logout, lolp);
        col.addView(meCard);
        Ui.spacer(col, Ui.dp(this, 18));

        // ---------- 注册 ----------
        col.addView(sectionTitle("注册新账号"));
        LinearLayout regCard = Ui.cardView(this, dark);
        TextView rgNote = Ui.label(this, "注册成功会给一串恢复码，忘记口令时只能靠它找回，请当场抄下来。节点关闭自助注册时，只有管理员能建号。",
                12f, Ui.sub(dark), false);
        rgNote.setLineSpacing(Ui.dp(this, 3), 1f);
        regCard.addView(rgNote);
        regUser = field("账号（3–32 位字母数字）", false);
        regPass = field("口令（至少 6 位）", true);
        regPass2 = field("再输一次", true);
        int i = 1;
        for (EditText e : new EditText[]{regUser, regPass, regPass2}) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, i == 1 ? 12 : 8);
            regCard.addView(e, lp);
            i++;
        }
        TextView regBtn = Ui.primaryButton(this, "注册");
        LinearLayout.LayoutParams rblp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rblp.topMargin = Ui.dp(this, 12);
        regBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                final String u = regUser.getText().toString().trim();
                final String pw = regPass.getText().toString();
                if (u.length() == 0 || pw.length() == 0) {
                    toast("账号和口令都要填");
                    return;
                }
                if (!pw.equals(regPass2.getText().toString())) {
                    toast("两次口令不一样");
                    return;
                }
                if (pw.length() < 6) {
                    toast("口令至少 6 位");
                    return;
                }
                call("/api/register", json("username", u, "password", pw), null, new Done() {
                    public void ok(JSONObject r) {
                        Store.setAcct(AccountActivity.this, r.optString("token"), u,
                                r.optJSONObject("user") != null ? r.optJSONObject("user").optString("role") : "user");
                        String code = r.optString("recovery_code");
                        regPass.setText("");
                        regPass2.setText("");
                        if (gate) {
                            Store.setGateSkipped(AccountActivity.this, false);
                            if (code.length() > 0) {
                                new AlertDialog.Builder(AccountActivity.this)
                                        .setTitle("把这串恢复码抄下来")
                                        .setMessage(code + "\n\n忘记口令时只有它能找回，只显示这一次。")
                                        .setPositiveButton("已抄好，进入软件", new android.content.DialogInterface.OnClickListener() {
                                            public void onClick(android.content.DialogInterface d, int w) {
                                                leave(true);
                                            }
                                        })
                                        .setCancelable(false)
                                        .show();
                                return;
                            }
                            leave(true);
                            return;
                        }
                        info(code.length() > 0
                                ? "注册成功。恢复码：" + code + "（只显示这一次，请抄好）"
                                : "注册成功，已登录");
                        paint();
                    }
                });
            }
        });
        regCard.addView(regBtn, rblp);
        col.addView(regCard);
        Ui.spacer(col, Ui.dp(this, 18));

        // ---------- 找回 ----------
        col.addView(sectionTitle("忘记口令"));
        LinearLayout recCard = Ui.cardView(this, dark);
        TextView rcNote = Ui.label(this, "填账号、恢复码和新口令。重置后旧口令立即失效，已登录的其它设备会被踢下线，并发放新的恢复码。",
                12f, Ui.sub(dark), false);
        rcNote.setLineSpacing(Ui.dp(this, 3), 1f);
        recCard.addView(rcNote);
        recUser = field("账号", false);
        recCode = field("恢复码 XXXX-XXXX-XXXX-XXXX", false);
        recPass = field("新口令（至少 6 位）", true);
        recPass2 = field("再输一次新口令", true);
        int j = 1;
        for (EditText e : new EditText[]{recUser, recCode, recPass, recPass2}) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, j == 1 ? 12 : 8);
            recCard.addView(e, lp);
            j++;
        }
        TextView recBtn = Ui.primaryButton(this, "重置口令");
        LinearLayout.LayoutParams rclp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rclp.topMargin = Ui.dp(this, 12);
        recBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                final String u = recUser.getText().toString().trim();
                final String c = recCode.getText().toString().trim();
                final String pw = recPass.getText().toString();
                if (u.length() == 0 || c.length() == 0 || pw.length() == 0) {
                    toast("账号、恢复码、新口令都要填");
                    return;
                }
                if (!pw.equals(recPass2.getText().toString())) {
                    toast("两次口令不一样");
                    return;
                }
                if (pw.length() < 6) {
                    toast("口令至少 6 位");
                    return;
                }
                call("/api/recover", json("username", u, "recovery", c, "new_password", pw), null, new Done() {
                    public void ok(JSONObject r) {
                        String code = r.optString("recovery_code");
                        recCode.setText("");
                        recPass.setText("");
                        recPass2.setText("");
                        info("口令已重置" + (code.length() > 0 ? "，新的恢复码：" + code + "（只显示这一次）" : ""));
                    }
                });
            }
        });
        recCard.addView(recBtn, rclp);
        col.addView(recCard);
        Ui.spacer(col, Ui.dp(this, 18));

        // ---------- 改密 ----------
        // 登录门模式下还没登录，改密/换恢复码用不上，先不摆出来。
        if (!gate) {
            col.addView(sectionTitle("修改口令"));
        LinearLayout pwCard = Ui.cardView(this, dark);
        TextView pwNote = Ui.label(this, "改完其它设备上的登录会一起失效，需要用新口令重新登录。", 12f, Ui.sub(dark), false);
        pwCard.addView(pwNote);
        pwOld = field("当前口令", true);
        pwNew = field("新口令（至少 6 位）", true);
        pwNew2 = field("再输一次新口令", true);
        int k = 1;
        for (EditText e : new EditText[]{pwOld, pwNew, pwNew2}) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, k == 1 ? 12 : 8);
            pwCard.addView(e, lp);
            k++;
        }
        TextView pwBtn = Ui.ghostButton(this, "保存新口令");
        LinearLayout.LayoutParams pblp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        pblp.topMargin = Ui.dp(this, 12);
        pwBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String o = pwOld.getText().toString();
                String n = pwNew.getText().toString();
                if (o.length() == 0 || n.length() == 0) {
                    toast("当前口令和新口令都要填");
                    return;
                }
                if (!n.equals(pwNew2.getText().toString())) {
                    toast("两次新口令不一样");
                    return;
                }
                if (n.length() < 6) {
                    toast("口令至少 6 位");
                    return;
                }
                call("/api/password", json("old", o, "new", n), Store.acctToken(AccountActivity.this), new Done() {
                    public void ok(JSONObject r) {
                        pwOld.setText("");
                        pwNew.setText("");
                        pwNew2.setText("");
                        info("口令已修改，下次登录用新口令");
                    }
                });
            }
        });
        pwCard.addView(pwBtn, pblp);
        col.addView(pwCard);
        Ui.spacer(col, Ui.dp(this, 18));

        // ---------- 恢复码 ----------
        col.addView(sectionTitle("恢复码"));
        LinearLayout codeCard = Ui.cardView(this, dark);
        TextView cNote = Ui.label(this, "换一个新的恢复码会让旧的立刻作废。新码只显示这一次。", 12f, Ui.sub(dark), false);
        codeCard.addView(cNote);
        TextView rot = Ui.ghostButton(this, "重新生成恢复码");
        LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rlp.topMargin = Ui.dp(this, 12);
        rot.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                call("/api/recovery/rotate", json(), Store.acctToken(AccountActivity.this), new Done() {
                    public void ok(JSONObject r) {
                        String code = r.optString("recovery_code");
                        recShow.setText(code);
                        recShow.setVisibility(View.VISIBLE);
                        info("旧码已作废，新码只显示这一次");
                    }
                });
            }
        });
        codeCard.addView(rot, rlp);
        recShow = Ui.label(this, "", 18f, Ui.ACCENT, true);
        recShow.setGravity(Gravity.CENTER);
        recShow.setPadding(0, Ui.dp(this, 14), 0, Ui.dp(this, 14));
        recShow.setVisibility(View.GONE);
        LinearLayout.LayoutParams csl = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        csl.topMargin = Ui.dp(this, 10);
        codeCard.addView(recShow, csl);
        col.addView(codeCard);
        }

        Ui.spacer(col, Ui.dp(this, 24));
        TextView foot = Ui.label(this, "口令以 argon2id 哈希存在你自己的节点上，连我们也看不到。",
                11.5f, Ui.sub(dark), false);
        foot.setGravity(Gravity.CENTER);
        col.addView(foot);

        setContentView(sc);
        paint();
    }

    private void paint() {
        boolean in = Store.acctToken(this).length() > 0;
        loginCard.setVisibility(in ? View.GONE : View.VISIBLE);
        meCard.setVisibility(in ? View.VISIBLE : View.GONE);
        if (in) {
            meName.setText(Store.acctUser(this));
            meRole.setText("admin".equals(Store.acctRole(this)) ? "管理员" : "成员");
        }
        if (urlField.getText().toString().trim().length() == 0) {
            urlField.setText(Store.acctUrl(this));
        }
    }

    // ---------- 网络 ----------

    /** 组请求体：偶数位是键，奇数位是值。org.json 的 put 会抛受检异常，这里统一吞掉。 */
    private JSONObject json(Object... kv) {
        JSONObject o = new JSONObject();
        try {
            for (int i = 0; i + 1 < kv.length; i += 2) {
                o.put(String.valueOf(kv[i]), kv[i + 1]);
            }
        } catch (Exception ignored) {
        }
        return o;
    }

    private interface Done {
        void ok(JSONObject r);
    }

    /**
     * 地址纠偏：8443 是账号服务的 TLS 口，填成 http:// 会在握手阶段就被断开，
     * 看起来像「地址输了也进不去」。这里按端口把协议自动改对，顺手去掉结尾的斜杠。
     */
    static String fixUrl(String raw) {
        String u = raw == null ? "" : raw.trim();
        while (u.endsWith("/")) u = u.substring(0, u.length() - 1);
        if (u.length() == 0) return u;
        if (!u.startsWith("http://") && !u.startsWith("https://")) u = "http://" + u;
        String lower = u.toLowerCase(java.util.Locale.US);
        boolean tlsPort = lower.endsWith(":8443") || lower.contains(":8443/");
        if (tlsPort && lower.startsWith("http://")) {
            u = "https://" + u.substring(7);
        }
        return u;
    }

    private void call(final String path, final JSONObject payload, final String token, final Done onOk) {
        final String base = fixUrl(Store.acctUrl(this));
        if (base.length() == 0) {
            toast("先填账号服务地址");
            return;
        }
        info("正在请求…");
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    URL u = new URL(base + path);
                    c = (HttpURLConnection) u.openConnection();
                    c.setConnectTimeout(6000);
                    c.setReadTimeout(10000);
                    c.setRequestMethod("POST");
                    c.setRequestProperty("Content-Type", "application/json");
                    c.setRequestProperty("X-Yun-Client", "安卓端 " + version());
                    if (token != null && token.length() > 0) {
                        c.setRequestProperty("Authorization", "Bearer " + token);
                    }
                    c.setDoOutput(true);
                    byte[] raw = payload.toString().getBytes(StandardCharsets.UTF_8);
                    OutputStream os = c.getOutputStream();
                    os.write(raw);
                    os.flush();
                    os.close();
                    int code = c.getResponseCode();
                    InputStream in = code >= 400 ? c.getErrorStream() : c.getInputStream();
                    final String text = in == null ? "" : readAll(in);
                    final int st = code;
                    runOnUiThread(new Runnable() {
                        public void run() {
                            try {
                                JSONObject o = new JSONObject(text.length() == 0 ? "{}" : text);
                                if (st >= 200 && st < 300) {
                                    onOk.ok(o);
                                } else {
                                    info(o.optString("error", "请求失败（HTTP " + st + "）" + brief(text)));
                                }
                            } catch (Exception e) {
                                info("请求失败（HTTP " + st + "）" + brief(text));
                            }
                        }
                    });
                } catch (final Exception e) {
                    runOnUiThread(new Runnable() {
                        public void run() {
                            info(netError(base, e));
                        }
                    });
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }).start();
    }

    /** 取返回体头一小段，用于把「HTTP 503」这种干巴巴的状态补成能看懂的一句。 */
    private static String brief(String text) {
        if (text == null) return "";
        String t = text.replaceAll("\\s+", " ").trim();
        if (t.length() == 0) return "";
        return " · " + (t.length() > 90 ? t.substring(0, 90) + "…" : t);
    }

    /** 网络异常翻人话：区分「连不上」「证书不对」「超时」。 */
    private static String netError(String base, Exception e) {
        String m = e == null ? "" : String.valueOf(e.getMessage());
        String low = m.toLowerCase(java.util.Locale.US);
        if (low.contains("failed to connect") || low.contains("connection refused")
                || low.contains("unreachable") || low.contains("no route")) {
            return "连不上 " + base + "：地址/端口不对，或手机和它不在同一个网络";
        }
        if (low.contains("ssl") || low.contains("certificate") || low.contains("handshake")) {
            return "TLS 握手失败：" + base + "。8443 请用 https://，8090 用 http://";
        }
        if (low.contains("timed out") || low.contains("timeout")) {
            return "等回应超时：" + base + "（对方没在 6 秒内接下连接）";
        }
        return "连不上账号服务：" + base + " · " + m;
    }

    private String version() {
        try {
            return getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception e) {
            return "4.0.0";
        }
    }

    private static String readAll(InputStream in) throws Exception {
        ByteArrayOutputStream bo = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) > 0) bo.write(buf, 0, n);
        in.close();
        return new String(bo.toByteArray(), StandardCharsets.UTF_8);
    }

    // ---------- 零件 ----------

    private EditText field(String hint, boolean secret) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setSingleLine(true);
        e.setTextSize(14.5f);
        e.setTextColor(Ui.text(dark));
        e.setHintTextColor(Ui.sub(dark));
        e.setBackground(Ui.round(Ui.field(dark), Ui.dp(this, 12), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f))));
        e.setPadding(Ui.dp(this, 14), Ui.dp(this, 11), Ui.dp(this, 14), Ui.dp(this, 11));
        if (secret) e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        return e;
    }

    private View sectionTitle(String s) {
        TextView t = Ui.label(this, s, 12.5f, Ui.sub(dark), true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = Ui.dp(this, 8);
        lp.leftMargin = Ui.dp(this, 4);
        t.setLayoutParams(lp);
        return t;
    }

    private void info(String s) {
        status.setText(s);
    }

    private void toast(String s) {
        Ui.toast(this, s);
    }
}
