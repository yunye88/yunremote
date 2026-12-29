package com.yunremote.controller;

import android.app.Activity;
import android.app.Dialog;
import android.content.Intent;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONObject;

/**
 * 登录首屏：账号 + 口令，底下小字「注册新用户 / 忘记口令」，最下面是版本号与作者。
 * 登录成功才进主页；不想登录也可以点最底下一行先连设备。
 */
public class LoginActivity extends Activity {

    /** 家里那台飞牛的账号服务，首次进来先替用户填好，省得又卡在「先填地址」。 */
    private static final String DEFAULT_URL = "http://192.168.0.21:8090";

    private boolean dark;
    private boolean busy;
    private EditText userField, passField;
    private TextView status;
    private TextView urlLine;
    private String version = "";

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        try {
            version = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
            version = "4.2.0";
        }
        if (Store.acctUrl(this).length() == 0) Store.setAcctUrl(this, DEFAULT_URL);
        build();
    }

    private void build() {
        LinearLayout root = Ui.column(this);
        root.setBackgroundColor(Ui.bg(dark));

        ScrollView sc = new ScrollView(this);
        sc.setFillViewport(false);
        LinearLayout col = Ui.column(this);
        int p = Ui.dp(this, 22);
        col.setPadding(p, Ui.dp(this, 34), p, Ui.dp(this, 18));
        sc.addView(col, new ScrollView.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT));

        // ---------- 品牌 ----------
        LinearLayout brand = Ui.column(this);
        brand.setGravity(Gravity.CENTER);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.drawable.ic_logo);
        int s = Ui.dp(this, 64);
        brand.addView(logo, new LinearLayout.LayoutParams(s, s));
        TextView name = Ui.label(this, "雲远程", 25f, Ui.text(dark), true);
        name.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.topMargin = Ui.dp(this, 12);
        brand.addView(name, nlp);
        TextView tag = Ui.label(this, "手机远程控制电脑", 12.5f, Ui.sub(dark), false);
        tag.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.topMargin = Ui.dp(this, 6);
        brand.addView(tag, tlp);
        col.addView(brand);
        Ui.spacer(col, Ui.dp(this, 26));

        // ---------- 登录卡 ----------
        LinearLayout card = Ui.cardView(this, dark);
        card.addView(Ui.label(this, "账号登录", 15f, Ui.text(dark), true));
        userField = field("账号", false);
        passField = field("口令", true);
        LinearLayout.LayoutParams flp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        flp.topMargin = Ui.dp(this, 14);
        card.addView(userField, flp);
        LinearLayout.LayoutParams flp2 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        flp2.topMargin = Ui.dp(this, 9);
        card.addView(passField, flp2);

        TextView loginBtn = Ui.primaryButton(this, "登录");
        LinearLayout.LayoutParams lb = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lb.topMargin = Ui.dp(this, 14);
        loginBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                doLogin();
            }
        });
        card.addView(loginBtn, lb);

        status = Ui.label(this, "", 12f, Ui.sub(dark), false);
        status.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 10);
        card.addView(status, slp);

        col.addView(card);
        Ui.spacer(col, Ui.dp(this, 16));

        // ---------- 注册 / 找回：小字 ----------
        LinearLayout links = Ui.row(this);
        links.setGravity(Gravity.CENTER);
        TextView reg = Ui.label(this, "注册新用户", 13f, Ui.ACCENT, false);
        reg.setPadding(Ui.dp(this, 10), Ui.dp(this, 8), Ui.dp(this, 10), Ui.dp(this, 8));
        reg.setClickable(true);
        reg.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                registerSheet();
            }
        });
        TextView dot = Ui.label(this, "·", 13f, Ui.sub(dark), false);
        TextView forgot = Ui.label(this, "忘记口令", 13f, Ui.ACCENT, false);
        forgot.setPadding(Ui.dp(this, 10), Ui.dp(this, 8), Ui.dp(this, 10), Ui.dp(this, 8));
        forgot.setClickable(true);
        forgot.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                recoverSheet();
            }
        });
        links.addView(reg);
        links.addView(dot);
        links.addView(forgot);
        col.addView(links);

        Ui.spacer(col, Ui.dp(this, 6));
        urlLine = Ui.label(this, urlText(), 11.5f, Ui.sub(dark), false);
        urlLine.setGravity(Gravity.CENTER);
        urlLine.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 6));
        urlLine.setClickable(true);
        urlLine.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                urlSheet();
            }
        });
        col.addView(urlLine);

        root.addView(sc, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                0, 1f));

        // ---------- 底部：版本号 + 作者 ----------
        LinearLayout foot = Ui.column(this);
        foot.setGravity(Gravity.CENTER);
        int fp = Ui.dp(this, 18);
        foot.setPadding(fp, Ui.dp(this, 10), fp, Ui.dp(this, 22));
        TextView ver = Ui.label(this, "雲远程 v" + version, 11.5f, Ui.sub(dark), false);
        ver.setGravity(Gravity.CENTER);
        foot.addView(ver);
        TextView author = Ui.label(this, "作者：雲晔", 11.5f, Ui.sub(dark), false);
        author.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.topMargin = Ui.dp(this, 4);
        foot.addView(author, alp);
        TextView skip = Ui.label(this, "暂不登录，先连设备", 11.5f, Ui.sub(dark), false);
        skip.setGravity(Gravity.CENTER);
        skip.setPadding(Ui.dp(this, 12), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 4));
        skip.setClickable(true);
        skip.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                Store.setGateSkipped(LoginActivity.this, true);
                MainActivity.sessionSkip = true;
                enter();
            }
        });
        LinearLayout.LayoutParams sklp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        sklp.topMargin = Ui.dp(this, 8);
        foot.addView(skip, sklp);
        root.addView(foot, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT));

        setContentView(root);
    }

    // ---------------- 动作 ----------------

    private void doLogin() {
        if (busy) return;
        final String u = userField.getText().toString().trim();
        final String pw = passField.getText().toString();
        if (u.length() == 0 || pw.length() == 0) {
            info("账号和口令都要填", Ui.sub(dark));
            return;
        }
        String base = AccountActivity.fixUrl(Store.acctUrl(this));
        if (base.length() == 0) {
            info("先设一下账号服务地址", Ui.DANGER);
            return;
        }
        busy = true;
        hideKeyboard();
        info("正在登录…", Ui.sub(dark));
        Net.post(base, "/api/login", Net.body("username", u, "password", pw), null,
                new Net.Ok() {
                    public void run(JSONObject r) {
                        busy = false;
                        JSONObject user = r.optJSONObject("user");
                        Store.setAcct(LoginActivity.this, r.optString("token"), u,
                                user != null ? user.optString("role", "user") : "user");
                        Store.setGateSkipped(LoginActivity.this, false);
                        passField.setText("");
                        enter();
                    }
                },
                new Net.Err() {
                    public void run(String m) {
                        busy = false;
                        info(m, Ui.DANGER);
                    }
                });
    }

    private void registerSheet() {
        sheet("注册新用户", "注册成功会给一串恢复码，忘记口令时只能靠它找回，请当场抄下来。",
                new String[]{"账号（3–32 位字母数字）", "口令（至少 6 位）", "再输一次口令"},
                new boolean[]{false, true, true}, "注册", new Filled() {
                    public void run(String[] v) {
                        String u = v[0].trim();
                        String pw = v[1];
                        if (u.length() == 0 || pw.length() == 0) {
                            info("账号和口令都要填", Ui.DANGER);
                            return;
                        }
                        if (!pw.equals(v[2])) {
                            info("两次口令不一样", Ui.DANGER);
                            return;
                        }
                        if (pw.length() < 6) {
                            info("口令至少 6 位", Ui.DANGER);
                            return;
                        }
                        info("正在注册…", Ui.sub(dark));
                        Net.post(AccountActivity.fixUrl(Store.acctUrl(LoginActivity.this)),
                                "/api/register", Net.body("username", u, "password", pw), null,
                                new Net.Ok() {
                                    public void run(JSONObject r) {
                                        JSONObject user = r.optJSONObject("user");
                                        Store.setAcct(LoginActivity.this, r.optString("token"), u,
                                                user != null ? user.optString("role", "user") : "user");
                                        Store.setGateSkipped(LoginActivity.this, false);
                                        String code = r.optString("recovery_code", "");
                                        if (code.length() > 0) {
                                            Ui.confirm(LoginActivity.this, "把这串恢复码抄下来",
                                                    code + "\n\n忘记口令时只有它能找回，只显示这一次。",
                                                    "已抄好，进入软件", false, new Runnable() {
                                                        public void run() {
                                                            enter();
                                                        }
                                                    });
                                        } else {
                                            enter();
                                        }
                                    }
                                },
                                new Net.Err() {
                                    public void run(String m) {
                                        info(m, Ui.DANGER);
                                    }
                                });
                    }
                });
    }

    private void recoverSheet() {
        sheet("找回口令", "填账号、恢复码和新口令。重置后旧口令立即失效，其它设备会被踢下线，并发放新的恢复码。",
                new String[]{"账号", "恢复码 XXXX-XXXX-XXXX-XXXX", "新口令（至少 6 位）", "再输一次新口令"},
                new boolean[]{false, false, true, true}, "重置口令", new Filled() {
                    public void run(String[] v) {
                        String u = v[0].trim();
                        String code = v[1].trim();
                        String pw = v[2];
                        if (u.length() == 0 || code.length() == 0 || pw.length() == 0) {
                            info("账号、恢复码、新口令都要填", Ui.DANGER);
                            return;
                        }
                        if (!pw.equals(v[3])) {
                            info("两次口令不一样", Ui.DANGER);
                            return;
                        }
                        if (pw.length() < 6) {
                            info("口令至少 6 位", Ui.DANGER);
                            return;
                        }
                        info("正在重置…", Ui.sub(dark));
                        Net.post(AccountActivity.fixUrl(Store.acctUrl(LoginActivity.this)),
                                "/api/recover",
                                Net.body("username", u, "recovery", code, "new_password", pw), null,
                                new Net.Ok() {
                                    public void run(JSONObject r) {
                                        userField.setText(u);
                                        passField.setText("");
                                        String nc = r.optString("recovery_code", "");
                                        info("口令已重置" + (nc.length() > 0 ? "，新恢复码：" + nc + "（只显示这一次）" : ""),
                                                nc.length() > 0 ? Ui.DANGER : Ui.sub(dark));
                                    }
                                },
                                new Net.Err() {
                                    public void run(String m) {
                                        info(m, Ui.DANGER);
                                    }
                                });
                    }
                });
    }

    private void urlSheet() {
        sheet("账号服务地址", "就是飞牛上那个账号服务的地址。内网填 http://192.168.0.21:8090；外网走 8443 的填 https://…:8443，写成 http:// 会自动改成 https。",
                new String[]{DEFAULT_URL}, new boolean[]{false}, "保存", new Filled() {
                    public void run(String[] v) {
                        String u = AccountActivity.fixUrl(v[0]);
                        if (!u.startsWith("http://") && !u.startsWith("https://")) {
                            info("地址要以 http:// 或 https:// 开头", Ui.DANGER);
                            return;
                        }
                        Store.setAcctUrl(LoginActivity.this, u);
                        urlLine.setText(urlText());
                        info("地址已保存", Ui.sub(dark));
                    }
                });
    }

    private void enter() {
        startActivity(new Intent(this, MainActivity.class));
        finish();
    }

    // ---------------- 零件 ----------------

    private String urlText() {
        return "账号服务 · " + AccountActivity.fixUrl(Store.acctUrl(this)) + "　修改";
    }

    interface Filled {
        void run(String[] values);
    }

    /** 自绘输入弹窗：系统 AlertDialog 在深色界面里会弹出一块白板。 */
    private void sheet(String title, String note, String[] hints, boolean[] secret,
                       String okText, final Filled onOk) {
        final Dialog dlg = new Dialog(this);
        dlg.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 22), Ui.line(dark),
                Math.max(1, Ui.dp(this, 0.5f))));
        int p = Ui.dp(this, 20);
        box.setPadding(p, p, p, p);
        box.addView(Ui.label(this, title, 16.5f, Ui.text(dark), true));
        if (note != null && note.length() > 0) {
            TextView n = Ui.label(this, note, 12f, Ui.sub(dark), false);
            n.setLineSpacing(Ui.dp(this, 3), 1f);
            LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            nlp.topMargin = Ui.dp(this, 8);
            box.addView(n, nlp);
        }
        final EditText[] es = new EditText[hints.length];
        for (int i = 0; i < hints.length; i++) {
            es[i] = field(hints[i], secret != null && i < secret.length && secret[i]);
            if (i == 0 && hints.length == 1) es[i].setText(Store.acctUrl(this));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, i == 0 ? 14 : 8);
            box.addView(es[i], lp);
        }
        LinearLayout btns = Ui.row(this);
        btns.setGravity(Gravity.END);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = Ui.dp(this, 18);
        TextView cancel = Ui.ghostButton(this, "取消");
        cancel.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
            }
        });
        TextView ok = Ui.primaryButton(this, okText);
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String[] out = new String[es.length];
                for (int i = 0; i < es.length; i++) out[i] = es[i].getText().toString();
                dlg.dismiss();
                onOk.run(out);
            }
        });
        LinearLayout.LayoutParams lp1 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp1.rightMargin = Ui.dp(this, 10);
        btns.addView(cancel, lp1);
        btns.addView(ok);
        box.addView(btns, blp);
        dlg.setContentView(box);
        Window w = dlg.getWindow();
        if (w != null) w.setBackgroundDrawable(Ui.round(0, 0, 0, 0));
        dlg.show();
        if (w != null) {
            w.setLayout(Math.min(Ui.dp(this, 380), (int) (getResources().getDisplayMetrics().widthPixels * 0.9f)),
                    ViewGroup.LayoutParams.WRAP_CONTENT);
        }
    }

    private EditText field(String hint, boolean secret) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setSingleLine(true);
        e.setTextSize(14.5f);
        e.setTextColor(Ui.text(dark));
        e.setHintTextColor(Ui.sub(dark));
        e.setBackground(Ui.round(Ui.field(dark), Ui.dp(this, 12), Ui.line(dark),
                Math.max(1, Ui.dp(this, 0.5f))));
        e.setPadding(Ui.dp(this, 14), Ui.dp(this, 11), Ui.dp(this, 14), Ui.dp(this, 11));
        if (secret) e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        return e;
    }

    private void info(String s, int color) {
        if (status == null) return;
        status.setText(s);
        status.setTextColor(color);
    }

    private void hideKeyboard() {
        try {
            InputMethodManager im = (InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
            View v = getCurrentFocus();
            if (im != null && v != null) im.hideSoftInputFromWindow(v.getWindowToken(), 0);
        } catch (Throwable ignored) {
        }
    }
}
