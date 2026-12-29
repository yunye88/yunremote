package com.yunremote.controller;

import android.app.Activity;
import android.app.Dialog;
import android.content.BroadcastReceiver;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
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
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.List;

/** 首页：品牌 + 连接入口 + 我的设备。 */
public class MainActivity extends Activity {

    /** 启动登录门：没登录先出账号页。 */
    private static final int REQ_ACCT = 7301;
    private boolean gateAsked = false;

    private boolean dark;
    private LinearLayout deviceBox;
    private TextView deviceCount;
    private TextView meshState;
    private TextView meshBtn;
    private String version = "";
    private final java.util.Map<String, TextView> statusMap = new java.util.HashMap<String, TextView>();
    private final java.util.Map<String, View> dotMap = new java.util.HashMap<String, View>();
    private boolean receiverOn = false;

    private final BroadcastReceiver meshReceiver = new BroadcastReceiver() {
        public void onReceive(Context c, Intent i) {
            refreshMesh();
        }
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        try {
            version = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
            version = "0.9.4";
        }
        buildUi();
        maybeGate();
    }

    /** 打开软件先过账号口令这一关；点「以后再说」就只用识别码连，不再每次拦。 */
    private void maybeGate() {
        if (gateAsked) return;
        if (Store.acctToken(this).length() > 0) return;
        if (Store.gateSkipped(this)) return;
        gateAsked = true;
        Intent i = new Intent(this, AccountActivity.class);
        i.putExtra("gate", true);
        startActivityForResult(i, REQ_ACCT);
    }

    @Override
    protected void onResume() {
        super.onResume();
        boolean d = Ui.dark(this);
        if (d != dark) {
            dark = d;
            buildUi();
        } else {
            Ui.systemBars(this, dark);
            refreshDevices();
        }
        registerMesh();
        refreshMesh();
    }

    @Override
    protected void onPause() {
        if (receiverOn) {
            try {
                unregisterReceiver(meshReceiver);
            } catch (Throwable ignored) {
            }
            receiverOn = false;
        }
        super.onPause();
    }

    private void registerMesh() {
        if (receiverOn) return;
        try {
            IntentFilter f = new IntentFilter(MeshVpnService.ACTION_STATE);
            if (android.os.Build.VERSION.SDK_INT >= 33) {
                registerReceiver(meshReceiver, f, Context.RECEIVER_NOT_EXPORTED);
            } else {
                registerReceiver(meshReceiver, f);
            }
            receiverOn = true;
        } catch (Throwable ignored) {
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req == REQ_ACCT) {
            gateAsked = false;
            buildUi();
            return;
        }
        if (req == Mesh.REQ_VPN) {
            if (res == RESULT_OK) {
                Mesh.start(this);
            } else {
                Ui.toast(this, "没有拿到 VPN 授权，外网通道开不起来");
            }
            refreshMesh();
        }
    }

    // ---------------- 界面 ----------------

    private void buildUi() {
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(Ui.bg(dark));

        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        sc.setFillViewport(true);

        LinearLayout col = Ui.column(this);
        int pad = Ui.dp(this, 18);
        // 底部留出导航条的高度，滚到底不会被压住
        col.setPadding(pad, Ui.dp(this, 16), pad, Ui.dp(this, 96));
        sc.addView(col, new ScrollView.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT));

        col.addView(brandRow());
        Ui.spacer(col, Ui.dp(this, 14));
        col.addView(accountBar());
        Ui.spacer(col, Ui.dp(this, 14));
        col.addView(quickCard());
        Ui.spacer(col, Ui.dp(this, 12));
        col.addView(meshCard());
        Ui.spacer(col, Ui.dp(this, 24));

        LinearLayout head = Ui.row(this);
        LinearLayout.LayoutParams hlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        head.addView(Ui.label(this, "我的设备", 15f, Ui.text(dark), true),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        deviceCount = Ui.label(this, "", 12.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        clp.rightMargin = Ui.dp(this, 12);
        head.addView(deviceCount, clp);
        TextView add = Ui.pill(this, "＋ 添加");
        add.setClickable(true);
        add.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                addDeviceDialog(null, null);
            }
        });
        head.addView(add);
        col.addView(head, hlp);

        // 设备是记在这台手机上的，登录与否都能直连——写清楚，免得以为「没登录怎么看得见」
        TextView devNote = Ui.label(this, "这些设备记在这台手机上，不登录也能连；登录账号只是多一层权限与同步。",
                11.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams dnlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        dnlp.topMargin = Ui.dp(this, 6);
        col.addView(devNote, dnlp);

        deviceBox = Ui.column(this);
        LinearLayout.LayoutParams dlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        dlp.topMargin = Ui.dp(this, 12);
        col.addView(deviceBox, dlp);

        Ui.spacer(col, Ui.dp(this, 26));
        col.addView(footer());

        root.addView(sc, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT));
        root.addView(bottomNav(), new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));

        setContentView(root);
        refreshDevices();
    }

    /** 三格底栏：设备 / 账户 / 设置。设备页是常驻页，另两格进各自的界面。 */
    private View bottomNav() {
        LinearLayout bar = Ui.row(this);
        bar.setPadding(Ui.dp(this, 8), Ui.dp(this, 6), Ui.dp(this, 8), Ui.dp(this, 8));
        bar.setBackground(Ui.round(Ui.card(dark), 0, Ui.line(dark), 0));
        View topLine = new View(this);
        topLine.setBackgroundColor(Ui.line(dark));

        String[] names = new String[]{"设备", "账户", "设置"};
        String[] glyphs = new String[]{"▤", "◍", "⚙"};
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
                    if (idx == 1) {
                        startActivity(new Intent(MainActivity.this, AccountActivity.class));
                    } else if (idx == 2) {
                        startActivity(new Intent(MainActivity.this, SettingsActivity.class));
                    }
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

    /** 账号条：登录了就显示名字和角色，没登录就是一个入口。 */
    private View accountBar() {
        LinearLayout card = Ui.row(this);
        card.setBackground(Ui.ripple(dark ? 0x14FFFFFF : 0x0F000000, Ui.dp(this, 16),
                Ui.round(Ui.cardAlt(dark), Ui.dp(this, 16), Ui.line(dark), Math.max(1, Ui.dp(this, 0.5f)))));
        int p = Ui.dp(this, 13);
        card.setPadding(p, p, p, p);
        card.setClickable(true);
        card.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startActivity(new Intent(MainActivity.this, AccountActivity.class));
            }
        });

        boolean in = Store.acctToken(this).length() > 0;
        TextView avatar = Ui.label(this, in ? initial(Store.acctUser(this)) : "云", 15f, 0xFFFFFFFF, true);
        avatar.setGravity(Gravity.CENTER);
        avatar.setBackground(Ui.gradient(0xFF43A0FF, Ui.ACCENT_DEEP, Ui.dp(this, 20)));
        int as = Ui.dp(this, 38);
        card.addView(avatar, new LinearLayout.LayoutParams(as, as));

        LinearLayout mid = Ui.column(this);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        mlp.leftMargin = Ui.dp(this, 11);
        mid.addView(Ui.label(this, in ? Store.acctUser(this) : "未登录",
                14.5f, Ui.text(dark), true));
        String role = in ? ("admin".equals(Store.acctRole(this)) ? "管理员" : "成员") : "点这里登录或注册账号";
        TextView roleT = Ui.label(this, role, 11.5f, in ? Ui.ACCENT : Ui.sub(dark), false);
        LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rlp.topMargin = Ui.dp(this, 3);
        mid.addView(roleT, rlp);
        card.addView(mid, mlp);

        card.addView(Ui.label(this, "›", 18f, Ui.sub(dark), false));
        return card;
    }

    private String initial(String user) {
        if (user == null || user.length() == 0) return "A";
        return user.substring(0, 1).toUpperCase();
    }

    private View brandRow() {
        LinearLayout row = Ui.row(this);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.drawable.ic_logo);
        int s = Ui.dp(this, 46);
        row.addView(logo, new LinearLayout.LayoutParams(s, s));

        LinearLayout mid = Ui.column(this);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        mlp.leftMargin = Ui.dp(this, 12);
        TextView name = Ui.label(this, "雲远程", 22f, Ui.text(dark), true);
        name.setLetterSpacing(-0.01f);
        mid.addView(name);
        LinearLayout meta = Ui.row(this);
        LinearLayout.LayoutParams metaLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        metaLp.topMargin = Ui.dp(this, 5);
        meta.addView(Ui.pill(this, "v" + version));
        TextView author = Ui.label(this, "作者：雲晔", 11.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.leftMargin = Ui.dp(this, 8);
        meta.addView(author, alp);
        mid.addView(meta, metaLp);
        row.addView(mid, mlp);

        TextView repo = Ui.pill(this, "GitHub ↗");
        repo.setClickable(true);
        repo.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW,
                            Uri.parse("https://github.com/yunye88/yunremote")));
                } catch (Exception e) {
                    Ui.toast(MainActivity.this, "没有可用的浏览器");
                }
            }
        });
        row.addView(repo);
        return row;
    }

    private View quickCard() {
        LinearLayout box = Ui.cardView(this, dark);

        LinearLayout head = Ui.row(this);
        head.addView(Ui.label(this, "连接这台电脑", 15f, Ui.text(dark), true),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        head.addView(Ui.pill(this, "局域网 / 外网"));
        box.addView(head);

        TextView tip = Ui.label(this, "电脑端「概览」里有地址和六位访问码，填上就能进。",
                12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.topMargin = Ui.dp(this, 6);
        box.addView(tip, tlp);

        final EditText addr = field("电脑地址", "192.168.0.60:8899", InputType.TYPE_CLASS_TEXT);
        LinearLayout.LayoutParams alp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        alp.topMargin = Ui.dp(this, 14);
        box.addView(addr, alp);

        LinearLayout line = Ui.row(this);
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        llp.topMargin = Ui.dp(this, 10);
        final EditText code = field("访问码", "六位访问码", InputType.TYPE_CLASS_NUMBER);
        code.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(6)});
        line.addView(code, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        TextView go = Ui.primaryButton(this, "连接");
        LinearLayout.LayoutParams glp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        glp.leftMargin = Ui.dp(this, 10);
        go.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                quickConnect(addr, code);
            }
        });
        line.addView(go, glp);
        box.addView(line, llp);

        LinearLayout tools = Ui.row(this);
        LinearLayout.LayoutParams toolsLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        toolsLp.topMargin = Ui.dp(this, 10);
        TextView scan = Ui.label(this, "扫描同一 Wi-Fi", 12.5f, Ui.ACCENT, false);
        scan.setPadding(0, Ui.dp(this, 6), Ui.dp(this, 16), Ui.dp(this, 6));
        scan.setClickable(true);
        scan.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                scanDialog();
            }
        });
        TextView paste = Ui.label(this, "粘贴电脑上的链接", 12.5f, Ui.ACCENT, false);
        paste.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 6));
        paste.setClickable(true);
        paste.setOnClickListener(new View.OnClickListener() {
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
        tools.addView(scan);
        tools.addView(paste);
        box.addView(tools, toolsLp);
        return box;
    }

    /** 快捷连接：填好就直接存进设备表并打开设备页。 */
    private void quickConnect(EditText addr, EditText code) {
        String hostRaw = addr.getText().toString().trim();
        String cd = code.getText().toString().trim();
        String[] parts = LanScanner.parseLink(hostRaw);
        if (parts != null && parts[0].length() > 0) hostRaw = parts[0];
        if (cd.length() == 0 && parts != null && parts[1] != null) cd = parts[1];
        if (hostRaw.length() == 0) {
            Ui.toast(this, "先填电脑地址");
            return;
        }
        if (cd.length() == 0) {
            Ui.toast(this, "还要填六位访问码");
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
        Store.upsert(this, d);
        Store.addLog(this, d.key(), "保存设备");
        code.setText("");
        hideKeyboard();
        openDevice(d);
    }

    private void refreshDevices() {
        if (deviceBox == null) return;
        deviceBox.removeAllViews();
        statusMap.clear();
        dotMap.clear();
        List<Device> list = Store.devices(this);
        deviceCount.setText(list.isEmpty() ? "" : (list.size() + " 台"));
        if (list.isEmpty()) {
            LinearLayout empty = Ui.cardView(this, dark);
            empty.setGravity(Gravity.CENTER);
            int v = Ui.dp(this, 14);
            empty.setPadding(v, Ui.dp(this, 26), v, Ui.dp(this, 26));
            TextView a = Ui.label(this, "还没有设备", 14.5f, Ui.text(dark), true);
            a.setGravity(Gravity.CENTER);
            empty.addView(a);
            TextView b = Ui.label(this, "手机连上家里的 Wi-Fi，点上面的按钮就能找到这台电脑。",
                    12.5f, Ui.sub(dark), false);
            b.setGravity(Gravity.CENTER);
            b.setLineSpacing(Ui.dp(this, 3), 1f);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.topMargin = Ui.dp(this, 8);
            empty.addView(b, lp);
            deviceBox.addView(empty);
            return;
        }
        for (final Device d : list) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.bottomMargin = Ui.dp(this, 10);
            deviceBox.addView(deviceRow(d), lp);
        }
        probeAll(list);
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
                                // 4G 下裸探局域网地址必然探不到，开了外网通道就别写「不在线」误导人
                                v.setText(d.addr() + (Mesh.on(MainActivity.this) ? " · 经外网通道" : " · 不在线"));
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

        View.OnClickListener open = new View.OnClickListener() {
            public void onClick(View v) {
                openDevice(d);
            }
        };
        card.setOnClickListener(open);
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

    // ---------------- 外网通道 ----------------

    private View meshCard() {
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 20), Ui.line(dark),
                Math.max(1, Ui.dp(this, 0.5f))));
        int p = Ui.dp(this, 16);
        box.setPadding(p, p, p, p);

        LinearLayout head = Ui.row(this);
        LinearLayout.LayoutParams hlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        TextView title = Ui.label(this, "外网通道", 14.5f, Ui.text(dark), true);
        head.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        meshState = Ui.label(this, "", 12f, Ui.sub(dark), false);
        head.addView(meshState);
        box.addView(head, hlp);

        TextView sub = Ui.label(this,
                "不用连 Wi-Fi。开启后手机和家里电脑进同一个虚拟局域网，4G 下直接用 " + Mesh.target() + " 连。",
                12f, Ui.sub(dark), false);
        sub.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 6);
        box.addView(sub, slp);

        meshBtn = Ui.label(this, "开启", 14f, 0xFFFFFFFF, true);
        meshBtn.setGravity(Gravity.CENTER);
        meshBtn.setPadding(Ui.dp(this, 16), Ui.dp(this, 12), Ui.dp(this, 16), Ui.dp(this, 12));
        meshBtn.setClickable(true);
        meshBtn.setFocusable(true);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = Ui.dp(this, 12);
        meshBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                toggleMesh();
            }
        });
        box.addView(meshBtn, blp);
        return box;
    }

    private void toggleMesh() {
        if (Mesh.on(this)) {
            Mesh.stop(this);
            refreshMesh();
            return;
        }
        if (!Mesh.libReady()) {
            Ui.toast(this, "这版安装包没带上组网内核，重装 arm64 版安装包");
            return;
        }
        Intent prep = Mesh.authIntent(this);
        if (prep != null) {
            startActivityForResult(prep, Mesh.REQ_VPN);
            return;
        }
        Mesh.start(this);
        refreshMesh();
    }

    private void refreshMesh() {
        if (meshState == null || meshBtn == null) return;
        final boolean on = Mesh.on(this);
        String err = Mesh.lastError(this);
        if (!on) {
            meshState.setText(err.length() > 0 ? "未连接" : "未开启");
            meshState.setTextColor(err.length() > 0 ? Ui.DANGER : Ui.sub(dark));
            meshBtn.setText("开启");
            meshBtn.setTextColor(0xFFFFFFFF);
            meshBtn.setBackground(Ui.ripple(0x33FFFFFF, Ui.dp(this, 15),
                    Ui.gradient(0xFF43A0FF, Ui.ACCENT_DEEP, Ui.dp(this, 15))));
            meshBtn.setContentDescription("开启外网通道");
            if (err.length() > 0) {
                meshBtn.setText("重新开启");
            }
            return;
        }
        meshState.setText("连接中…");
        meshState.setTextColor(Ui.sub(dark));
        meshBtn.setText("关闭");
        meshBtn.setTextColor(Ui.text(dark));
        meshBtn.setBackground(Ui.ripple(dark ? 0x1FFFFFFF : 0x14000000, Ui.dp(this, 14),
                Ui.round(Ui.cardAlt(dark), Ui.dp(this, 14), Ui.line(dark),
                        Math.max(1, Ui.dp(this, 0.5f)))));
        meshBtn.setContentDescription("关闭外网通道");
        new Thread(new Runnable() {
            public void run() {
                final org.json.JSONObject st = Mesh.status();
                final boolean running = st.optBoolean("running", false);
                final String ip = st.optString("ip", Mesh.ip(MainActivity.this));
                // 通道起来了还要再验一次「能不能真到电脑」，不然用户看到「已连接」却连不上会懵
                final String probeErr = running ? Mesh.probe() : null;
                runOnUiThread(new Runnable() {
                    public void run() {
                        if (meshState == null) return;
                        if (!Mesh.on(MainActivity.this)) return;
                        if (running) {
                            if (probeErr == null) {
                                meshState.setText("已连接 · " + ip + " · 电脑 " + Mesh.target() + " 已通");
                                meshState.setTextColor(0xFF34C759);
                            } else {
                                meshState.setText("已连接 · " + ip + " · 电脑未通");
                                meshState.setTextColor(Ui.DANGER);
                                Ui.toast(MainActivity.this, probeErr);
                            }
                        } else {
                            String e = st.optString("error", "");
                            meshState.setText(e.length() > 0 ? "未连上" : "正准备…");
                            meshState.setTextColor(e.length() > 0 ? Ui.DANGER : Ui.sub(dark));
                        }
                    }
                });
            }
        }, "mesh-status").start();
    }

    private View footer() {
        LinearLayout col = Ui.column(this);
        col.setGravity(Gravity.CENTER);
        TextView a = Ui.label(this, "安卓控制端 · 电脑端与穿透端同一套内核", 11.5f, Ui.sub(dark), false);
        a.setGravity(Gravity.CENTER);
        col.addView(a);
        final TextView b = Ui.label(this, "开源 · AGPL-3.0 · GitHub 仓库", 11.5f, Ui.ACCENT, false);
        b.setGravity(Gravity.CENTER);
        b.setPadding(0, Ui.dp(this, 6), 0, 0);
        b.setClickable(true);
        b.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW,
                            Uri.parse("https://github.com/yunye88/yunremote")));
                } catch (Exception e) {
                    Ui.toast(MainActivity.this, "没有可用的浏览器");
                }
            }
        });
        col.addView(b);
        return col;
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

        final EditText addr = field("电脑地址", "192.168.0.60:8899", InputType.TYPE_CLASS_TEXT);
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

        LinearLayout paste = Ui.row(this);
        LinearLayout.LayoutParams plp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        plp.topMargin = Ui.dp(this, 12);
        TextView pasteBtn = Ui.label(this, "粘贴电脑上的链接，自动填好", 12.5f, Ui.ACCENT, false);
        pasteBtn.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 6));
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
        paste.addView(pasteBtn);
        box.addView(paste, plp);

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
        LinearLayout wrap = null;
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

    /** 点一台设备先进设备页（识别码、访问码、状态、操作记录），再从那儿开始远控。 */
    private void openDevice(Device d) {
        Intent i = new Intent(this, DeviceActivity.class);
        i.putExtra("host", d.host);
        i.putExtra("port", d.port);
        startActivity(i);
    }
}
