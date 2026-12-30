package com.yunremote.controller;

import android.app.Activity;
import android.app.Dialog;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowManager;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * 主页（第一页）：只看这个账号名下挂着的设备——几台、各叫什么，点一台进详情。
 * 外网通道与缓存清理、检查更新都在第二页「设置」里，主页不放卡片堆。
 */
public class MainActivity extends Activity {

    private boolean dark;
    private LinearLayout deviceBox;
    private TextView deviceCount;
    private TextView accountName, accountSub, noteLine, meshState;
    private View meshDot;
    private String version = "";
    private final Map<String, TextView> statusMap = new HashMap<String, TextView>();
    private final Map<String, View> dotMap = new HashMap<String, View>();
    /** 账号目录里的设备名（服务端 /api/devices），只用来在标题下写「目录里有几台、叫什么」。 */
    private final List<String> dirNames = new ArrayList<String>();
    private boolean dirLoaded = false;
    private boolean dirError = false;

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
        if (gate()) return;
        buildUi();
    }

    /** 登录页选过「暂不登录」：只在本次运行有效，下次冷启动还是先出登录页。 */
    static boolean sessionSkip = false;

    /** 打开软件先出登录页；只有本次运行里选过「暂不登录」才直接进设备页。 */
    private boolean gate() {
        if (Store.acctToken(this).length() > 0) return false;
        if (sessionSkip) return false;
        startActivity(new Intent(this, LoginActivity.class));
        finish();
        return true;
    }

    @Override
    public void onNewIntent(Intent i) {
        super.onNewIntent(i);
        buildUi();
    }

    @Override
    protected void onResume() {
        super.onResume();
        boolean d = Ui.dark(this);
        if (d != dark) {
            dark = d;
            buildUi();
            return;
        }
        Ui.systemBars(this, dark);
        refreshDevices();
        refreshMeshLine();
        loadDirectory();
    }

    // ---------------- 界面 ----------------

    private void buildUi() {
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(Ui.bg(dark));

        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        LinearLayout col = Ui.column(this);
        int pad = Ui.dp(this, 18);
        col.setPadding(pad, Ui.dp(this, 12), pad, Ui.dp(this, 96));
        sc.addView(col, new ScrollView.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT));

        col.addView(accountRow());
        Ui.spacer(col, Ui.dp(this, 18));
        col.addView(headRow());
        Ui.spacer(col, Ui.dp(this, 6));

        noteLine = Ui.label(this, "", 11.5f, Ui.sub(dark), false);
        noteLine.setLineSpacing(Ui.dp(this, 3), 1f);
        col.addView(noteLine);
        Ui.spacer(col, Ui.dp(this, 14));

        deviceBox = Ui.column(this);
        col.addView(deviceBox);
        Ui.spacer(col, Ui.dp(this, 22));

        col.addView(meshBar());

        root.addView(sc, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT));
        root.addView(bottomNav(), new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));

        setContentView(root);
        refreshDevices();
        refreshMeshLine();
    }

    /** 顶部一行身份：朝气像 + 名字 + 角色，点一下进「账号与节点」。 */
    private View accountRow() {
        boolean in = Store.acctToken(this).length() > 0;
        LinearLayout row = Ui.row(this);
        row.setClickable(true);
        row.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(this, 16),
                Ui.round(0, Ui.dp(this, 16), 0, 0)));
        int p = Ui.dp(this, 6);
        row.setPadding(p, p, p, p);
        row.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startActivity(new Intent(MainActivity.this, AccountActivity.class));
            }
        });

        TextView avatar = Ui.label(this, in ? initial(Store.acctUser(this)) : "云", 14f, 0xFFFFFFFF, true);
        avatar.setGravity(Gravity.CENTER);
        avatar.setBackground(Ui.gradient(0xFF43A0FF, Ui.ACCENT_DEEP, Ui.dp(this, 18)));
        int s = Ui.dp(this, 34);
        row.addView(avatar, new LinearLayout.LayoutParams(s, s));

        LinearLayout mid = Ui.column(this);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        mlp.leftMargin = Ui.dp(this, 11);
        accountName = Ui.label(this, in ? Store.acctUser(this) : "未登录", 15.5f, Ui.text(dark), true);
        mid.addView(accountName);
        accountSub = Ui.label(this, in ? roleText() : "点这里登录账号", 11.5f,
                in ? Ui.ACCENT : Ui.sub(dark), false);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 3);
        mid.addView(accountSub, slp);
        row.addView(mid, mlp);

        row.addView(Ui.label(this, "账号 ›", 12f, Ui.sub(dark), false));
        return row;
    }

    private String roleText() {
        return "admin".equals(Store.acctRole(this)) ? "管理员" : "成员";
    }

    private String initial(String user) {
        if (user == null || user.length() == 0) return "A";
        return user.substring(0, 1).toUpperCase();
    }

    /** 标题行：我的设备 + 台数 + 添加。 */
    private View headRow() {
        LinearLayout head = Ui.row(this);
        head.addView(Ui.label(this, "我的设备", 21f, Ui.text(dark), true),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        deviceCount = Ui.label(this, "", 12.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp.rightMargin = Ui.dp(this, 10);
        head.addView(deviceCount, clp);
        TextView add = Ui.pill(this, "＋ 添加");
        add.setClickable(true);
        add.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                addDeviceDialog(null, null);
            }
        });
        head.addView(add);
        return head;
    }

    /** 底部细条：外网通道状态，点它进设置去开关。 */
    private View meshBar() {
        LinearLayout bar = Ui.row(this);
        bar.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(this, 14),
                Ui.round(Ui.cardAlt(dark), Ui.dp(this, 14), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f)))));
        int p = Ui.dp(this, 12);
        bar.setPadding(p, p, p, p);
        bar.setClickable(true);
        bar.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startActivity(new Intent(MainActivity.this, SettingsActivity.class));
            }
        });
        meshDot = Ui.dot(this, false);
        bar.addView(meshDot);
        TextView label = Ui.label(this, "外网通道", 12.5f, Ui.text(dark), false);
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        llp.leftMargin = Ui.dp(this, 8);
        bar.addView(label, llp);
        meshState = Ui.label(this, "", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        mlp.leftMargin = Ui.dp(this, 8);
        bar.addView(meshState, mlp);
        bar.addView(Ui.label(this, "设置 ›", 12f, Ui.sub(dark), false));
        return bar;
    }

    /** 两格底栏：设备是常驻页，设置进第二页。 */
    private View bottomNav() {
        LinearLayout bar = Ui.row(this);
        bar.setPadding(Ui.dp(this, 8), Ui.dp(this, 6), Ui.dp(this, 8), Ui.dp(this, 8));
        bar.setBackground(Ui.round(Ui.card(dark), 0, Ui.line(dark), 0));
        View topLine = new View(this);
        topLine.setBackgroundColor(Ui.line(dark));

        String[] names = new String[]{"设备", "多设备", "设置"};
        String[] glyphs = new String[]{"▤", "▦", "⚙"};
        for (int i = 0; i < names.length; i++) {
            final int idx = i;
            LinearLayout item = Ui.column(this);
            item.setGravity(Gravity.CENTER);
            item.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 2));
            boolean active = idx == 0;
            TextView g = Ui.label(this, glyphs[idx], 18f,
                    active ? Ui.ACCENT : Ui.sub(dark), active);
            g.setGravity(Gravity.CENTER);
            item.addView(g);
            TextView lb = Ui.label(this, names[idx], 10.5f,
                    active ? Ui.ACCENT : Ui.sub(dark), false);
            lb.setGravity(Gravity.CENTER);
            LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            llp.topMargin = Ui.dp(this, 3);
            item.addView(lb, llp);
            item.setClickable(true);
            item.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(this, 14),
                    Ui.round(0, Ui.dp(this, 14), 0, 0)));
            item.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    if (idx == 1) startActivity(new Intent(MainActivity.this, MultiActivity.class));
                    else if (idx == 2) startActivity(new Intent(MainActivity.this, SettingsActivity.class));
                }
            });
            bar.addView(item, new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        }

        LinearLayout wrap = Ui.column(this);
        wrap.addView(topLine, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                Math.max(1, Ui.dp(this, 0.5f))));
        wrap.addView(bar);
        return wrap;
    }

    // ---------------- 设备 ----------------

    private void refreshDevices() {
        if (deviceBox == null) return;
        deviceBox.removeAllViews();
        statusMap.clear();
        dotMap.clear();
        List<Device> list = Store.devices(this);
        int total = list.size() + dirNames.size();
        deviceCount.setText(total + " 台");
        if (noteLine != null) noteLine.setText(noteText(list.size()));

        if (list.isEmpty()) {
            LinearLayout empty = Ui.cardView(this, dark);
            empty.setGravity(Gravity.CENTER);
            int v = Ui.dp(this, 14);
            empty.setPadding(v, Ui.dp(this, 26), v, Ui.dp(this, 26));
            TextView a = Ui.label(this, dirNames.isEmpty() ? "还没有设备" : "目录里的设备还没配地址", 14.5f,
                    Ui.text(dark), true);
            a.setGravity(Gravity.CENTER);
            empty.addView(a);
            TextView b = Ui.label(this, "点右上角「＋ 添加」，把电脑端「概览」里的地址和六位访问码填进来；手机和电脑在同一个 Wi-Fi 时，也可以点「搜索同一 Wi-Fi」。",
                    12f, Ui.sub(dark), false);
            b.setGravity(Gravity.CENTER);
            b.setLineSpacing(Ui.dp(this, 3), 1f);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, 8);
            empty.addView(b, lp);
            deviceBox.addView(empty);
        }
        for (final Device d : list) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.bottomMargin = Ui.dp(this, 10);
            deviceBox.addView(deviceRow(d), lp);
        }
        if (!list.isEmpty()) probeAll(list);
    }

    /** 标题下那句：账号名 + 目录里几台、叫什么。 */
    private String noteText(int localCount) {
        boolean in = Store.acctToken(this).length() > 0;
        if (!in) return "未登录 · 设备只记在这台手机上，登录后能看到账号目录。";
        StringBuilder sb = new StringBuilder();
        sb.append("账号 ").append(Store.acctUser(this)).append(" · ");
        if (!dirLoaded) {
            sb.append(dirError ? "账号目录没读到（节点连不上）" : "正在读取账号目录…");
        } else if (dirNames.isEmpty()) {
            sb.append("目录里还没有绑定设备（在电脑端用绑定码挂到这个账号下）");
        } else {
            sb.append("目录 ").append(dirNames.size()).append(" 台：");
            for (int i = 0; i < dirNames.size(); i++) {
                if (i > 0) sb.append("、");
                sb.append(dirNames.get(i));
            }
        }
        if (localCount > 0) sb.append(" · 本机已记 ").append(localCount).append(" 个可直连地址");
        return sb.toString();
    }

    /** 每台的在线状态单独探，探不到就写「不在线」，不影响点进去重试。 */
    private void probeAll(List<Device> list) {
        for (final Device d : list) {
            new Thread(new Runnable() {
                public void run() {
                    final LanScanner.Found f = LanScanner.ping(d.host, d.port);
                    runOnUiThread(new Runnable() {
                        public void run() {
                            TextView v = statusMap.get(d.key());
                            View dot = dotMap.get(d.key());
                            if (v == null) return;
                            if (f == null) {
                                v.setText(d.addr() + (Mesh.on(MainActivity.this) ? " · 经外网通道" : " · 未连上，点开重试"));
                                v.setTextColor(Ui.sub(dark));
                                Ui.paintDot(dot, false);
                            } else {
                                String ver = f.version.isEmpty() ? "" : " v" + f.version;
                                v.setText(d.addr() + " · 在线" + ver);
                                v.setTextColor(0xFF34C759);
                                Ui.paintDot(dot, true);
                            }
                        }
                    });
                }
            }).start();
        }
    }

    private View deviceRow(final Device d) {
        LinearLayout card = Ui.column(this);
        card.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(this, 18),
                Ui.round(Ui.card(dark), Ui.dp(this, 18), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f)))));
        int p = Ui.dp(this, 14);
        card.setPadding(p, p, p, p);
        card.setClickable(true);
        card.setElevation(Ui.dp(this, dark ? 0 : 2));

        LinearLayout row = Ui.row(this);
        card.addView(row);

        View dot = Ui.dot(this, false);
        dotMap.put(d.key(), dot);
        row.addView(dot);

        LinearLayout mid = Ui.column(this);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        mlp.leftMargin = Ui.dp(this, 11);
        TextView nm = Ui.label(this, d.name == null || d.name.isEmpty() ? d.host : d.name,
                15.5f, Ui.text(dark), true);
        mid.addView(nm);
        TextView ad = Ui.label(this, d.addr() + " · 检测中…", 11.5f, Ui.sub(dark), false);
        ad.setTypeface(Typeface.MONOSPACE);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.topMargin = Ui.dp(this, 4);
        mid.addView(ad, alp);
        statusMap.put(d.key(), ad);
        row.addView(mid, mlp);

        row.addView(Ui.label(this, "›", 18f, Ui.sub(dark), false));

        card.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                openDevice(d);
            }
        });
        card.setOnLongClickListener(new View.OnLongClickListener() {
            public boolean onLongClick(View v) {
                Ui.confirm(MainActivity.this, "删除这台设备",
                        "只从手机里删掉这条记录，电脑那边不受影响。", "删除", true,
                        new Runnable() {
                            public void run() {
                                Store.remove(MainActivity.this, d);
                                refreshDevices();
                            }
                        });
                return true;
            }
        });
        return card;
    }

    // ---------------- 账号目录 ----------------

    private void loadDirectory() {
        final String token = Store.acctToken(this);
        String base = AccountActivity.fixUrl(Store.acctUrl(this));
        if (token.length() == 0 || base.length() == 0) {
            if (!dirNames.isEmpty() || !dirLoaded) {
                dirNames.clear();
                dirLoaded = false;
                if (deviceBox != null) refreshDevices();
            }
            return;
        }
        Net.get(base + "/api/devices", token, new Net.Ok() {
            public void run(JSONObject body) {
                JSONArray arr = body.optJSONArray("devices");
                List<String> next = new ArrayList<String>();
                if (arr != null) {
                    for (int i = 0; i < arr.length(); i++) {
                        JSONObject o = arr.optJSONObject(i);
                        if (o == null) continue;
                        String n = o.optString("name", "").trim();
                        if (n.length() == 0) n = "未命名设备";
                        next.add(n);
                    }
                }
                dirNames.clear();
                dirNames.addAll(next);
                dirLoaded = true;
                dirError = false;
                refreshDevices();
            }
        }, new Net.Err() {
            public void run(String m) {
                // 目录读不到不算错，别把登录状态也顶掉；标题行会写「账号目录没读到」
                dirError = true;
                if (deviceBox == null) return;
                refreshDevices();
            }
        });
    }

    private void refreshMeshLine() {
        if (meshState == null) return;
        boolean on = Mesh.on(this);
        String ip = Mesh.ip(this);
        if (on) {
            meshState.setText("已开启" + (ip.length() > 0 ? " · " + ip : "") + " · 4G 可直接连");
            meshState.setTextColor(0xFF34C759);
        } else {
            String err = Mesh.lastError(this);
            meshState.setText(err.length() > 0 ? "未连上 · 点设置重开" : "未开启 · 4G 下连不上时来开");
            meshState.setTextColor(err.length() > 0 ? Ui.DANGER : Ui.sub(dark));
        }
        if (meshDot != null) Ui.paintDot(meshDot, on);
    }

    // ---------------- 添加设备 ----------------

    private void addDeviceDialog(String presetHost, String presetCode) {
        final Dialog dlg = new Dialog(this);
        dlg.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 24), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f))));
        int p = Ui.dp(this, 20);
        box.setPadding(p, p, p, p);

        box.addView(Ui.label(this, "连接新设备", 17.5f, Ui.text(dark), true));
        TextView tip = Ui.label(this, "电脑端「概览 → 手机访问」里能看到地址和六位访问码。",
                12.5f, Ui.sub(dark), false);
        tip.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.topMargin = Ui.dp(this, 6);
        box.addView(tip, tlp);

        final EditText addr = field("电脑地址", Mesh.on(this) ? Mesh.target() : "192.168.0.60:8899",
                InputType.TYPE_CLASS_TEXT);
        if (presetHost != null) addr.setText(presetHost);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.topMargin = Ui.dp(this, 16);
        box.addView(addr, alp);

        final EditText code = field("访问码", "六位数字", InputType.TYPE_CLASS_NUMBER);
        code.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(6)});
        if (presetCode != null) code.setText(presetCode);
        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp.topMargin = Ui.dp(this, 10);
        box.addView(code, clp);

        LinearLayout actions = Ui.row(this);
        LinearLayout.LayoutParams plp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        plp.topMargin = Ui.dp(this, 12);
        TextView pasteBtn = Ui.label(this, "粘贴电脑上的链接", 12.5f, Ui.ACCENT, false);
        pasteBtn.setPadding(0, Ui.dp(this, 6), Ui.dp(this, 14), Ui.dp(this, 6));
        pasteBtn.setClickable(true);
        pasteBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                if (cm == null || !cm.hasPrimaryClip() || cm.getPrimaryClip() == null
                        || cm.getPrimaryClip().getItemCount() == 0) {
                    Ui.toast(MainActivity.this, "剪贴板是空的");
                    return;
                }
                CharSequence cs = cm.getPrimaryClip().getItemAt(0).coerceToText(MainActivity.this);
                String[] parts = LanScanner.parseLink(cs == null ? null : cs.toString());
                if (parts == null) {
                    Ui.toast(MainActivity.this, "这段内容里没有地址");
                    return;
                }
                addr.setText(parts[0]);
                if (parts[1] != null && parts[1].length() > 0) code.setText(parts[1]);
            }
        });
        TextView scan = Ui.label(this, "搜索同一 Wi-Fi", 12.5f, Ui.ACCENT, false);
        scan.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 6));
        scan.setClickable(true);
        scan.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
                scanDialog();
            }
        });
        actions.addView(pasteBtn);
        actions.addView(scan);
        box.addView(actions, plp);

        LinearLayout btns = Ui.row(this);
        btns.setGravity(Gravity.END);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = Ui.dp(this, 18);
        TextView cancel = Ui.ghostButton(this, "取消");
        cancel.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
            }
        });
        TextView ok = Ui.primaryButton(this, "连接");
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String hostRaw = addr.getText().toString().trim();
                String cd = code.getText().toString().trim();
                String[] parts = LanScanner.parseLink(hostRaw);
                if (parts != null && parts[0].length() > 0) hostRaw = parts[0];
                if (cd.length() == 0 && parts != null && parts[1].length() > 0) cd = parts[1];
                if (hostRaw.length() == 0) {
                    Ui.toast(MainActivity.this, "先填电脑地址");
                    return;
                }
                if (cd.length() == 0) {
                    Ui.toast(MainActivity.this, "还要填六位访问码");
                    return;
                }
                String host = hostRaw;
                int port = LanScanner.PORT;
                int colon = hostRaw.lastIndexOf(':');
                if (colon > 0 && colon < hostRaw.length() - 1) {
                    try {
                        port = Integer.parseInt(hostRaw.substring(colon + 1));
                        host = hostRaw.substring(0, colon);
                    } catch (Exception ignored) {
                    }
                }
                Device d = new Device(host, host, port, cd);
                d.lastAt = System.currentTimeMillis();
                Store.upsert(MainActivity.this, d);
                Store.addLog(MainActivity.this, d.key(), "添加设备");
                dlg.dismiss();
                hideKeyboard();
                openDevice(d);
            }
        });
        LinearLayout.LayoutParams olp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        olp.leftMargin = Ui.dp(this, 10);
        btns.addView(cancel);
        btns.addView(ok, olp);
        box.addView(btns, blp);

        dlg.setContentView(box);
        dlg.setCanceledOnTouchOutside(true);
        Window w = dlg.getWindow();
        if (w != null) {
            w.setBackgroundDrawable(Ui.round(0, 0, 0, 0));
            w.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_VISIBLE
                    | WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        }
        dlg.show();
        if (w != null) {
            w.setLayout(Math.min(Ui.dp(this, 420),
                            (int) (getResources().getDisplayMetrics().widthPixels * 0.92f)),
                    ViewGroup.LayoutParams.WRAP_CONTENT);
        }
        addr.requestFocus();
    }

    private EditText field(String label, String hint, int inputType) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setTextSize(15f);
        e.setTextColor(Ui.text(dark));
        e.setHintTextColor(Ui.sub(dark));
        e.setInputType(inputType);
        e.setSingleLine(true);
        e.setBackground(Ui.round(Ui.field(dark), Ui.dp(this, 13), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f))));
        int p = Ui.dp(this, 13);
        e.setPadding(p, p, p, p);
        e.setContentDescription(label);
        return e;
    }

    private void hideKeyboard() {
        try {
            InputMethodManager im = (InputMethodManager) getSystemService(Context.INPUT_METHOD_SERVICE);
            if (im != null && getCurrentFocus() != null) {
                im.hideSoftInputFromWindow(getCurrentFocus().getWindowToken(), 0);
            }
        } catch (Exception ignored) {
        }
    }

    // ---------------- 扫描 ----------------

    private void scanDialog() {
        final Dialog dlg = new Dialog(this);
        dlg.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 24), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f))));
        int p = Ui.dp(this, 20);
        box.setPadding(p, p, p, p);

        box.addView(Ui.label(this, "搜索同一 Wi-Fi", 17.5f, Ui.text(dark), true));
        final TextView status = Ui.label(this, "正在扫描 8899 端口…", 12.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 6);
        box.addView(status, slp);

        final LinearLayout results = Ui.column(this);
        LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rlp.topMargin = Ui.dp(this, 12);
        box.addView(results, rlp);

        TextView close = Ui.ghostButton(this, "关闭");
        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp.topMargin = Ui.dp(this, 16);
        close.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
            }
        });
        box.addView(close, clp);

        dlg.setContentView(box);
        Window w = dlg.getWindow();
        if (w != null) w.setBackgroundDrawable(Ui.round(0, 0, 0, 0));
        dlg.show();
        if (w != null) {
            w.setLayout(Math.min(Ui.dp(this, 420),
                            (int) (getResources().getDisplayMetrics().widthPixels * 0.92f)),
                    ViewGroup.LayoutParams.WRAP_CONTENT);
        }

        final String selfIp = LanScanner.selfIp();
        if (selfIp != null) status.setText("手机地址 " + selfIp + "，正在扫描同一网段…");

        LanScanner.scan(this, new LanScanner.Listener() {
            public void onFound(final LanScanner.Found f) {
                LinearLayout item = Ui.row(MainActivity.this);
                item.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(MainActivity.this, 14),
                        Ui.round(Ui.cardAlt(dark), Ui.dp(MainActivity.this, 14),
                                Ui.line(dark), Math.max(1, Ui.dp(MainActivity.this, 0.5f)))));
                int ip = Ui.dp(MainActivity.this, 12);
                item.setPadding(ip, ip, ip, ip);
                item.setClickable(true);
                LinearLayout col = Ui.column(MainActivity.this);
                String nm = f.name == null || f.name.isEmpty() ? "雲远程电脑" : f.name;
                col.addView(Ui.label(MainActivity.this, nm, 14.5f, Ui.text(dark), true));
                String meta = f.host + ":" + f.port + (f.version.isEmpty() ? "" : " · v" + f.version)
                        + (f.lan ? "" : " · 未开手机访问");
                TextView m = Ui.label(MainActivity.this, meta, 12f, f.lan ? Ui.sub(dark) : Ui.DANGER, false);
                LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                mlp.topMargin = Ui.dp(MainActivity.this, 3);
                col.addView(m, mlp);
                item.addView(col);
                item.setOnClickListener(new View.OnClickListener() {
                    public void onClick(View v) {
                        dlg.dismiss();
                        addDeviceDialog(f.host + ":" + f.port, null);
                    }
                });
                LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                lp.topMargin = Ui.dp(MainActivity.this, 8);
                results.addView(item, lp);
                status.setText("已找到 " + results.getChildCount() + " 台");
            }

            public void onFinish(int count) {
                if (count == 0) {
                    status.setText("没找到。确认电脑开着「雲远程」、和手机在同一个 Wi-Fi。");
                } else {
                    status.setText("找到 " + count + " 台，点一下填地址。");
                }
            }
        });
    }

    // ---------------- 跳转 ----------------

    /** 点一台设备进详情页（识别码、访问码、状态、操作记录），再从那儿开始远控。 */
    private void openDevice(Device d) {
        Intent i = new Intent(this, DeviceActivity.class);
        i.putExtra("host", d.host);
        i.putExtra("port", d.port);
        startActivity(i);
    }
}
