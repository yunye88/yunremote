package com.yunremote.controller;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.util.ArrayList;
import java.util.List;

/**
 * 多设备一屏：缩略图预览、分组、分组输入、批量分发。
 *
 * <p>缩略图是「要一张就断」的，不是常驻多路视频流：手机 4G 上开十一条流会直接卡死。
 * 分组只存在手机本地；分组输入只打字，不广播鼠标——鼠标坐标在不同分辨率上必然点歪。
 */
public final class MultiActivity extends Activity {

    private static final int REQ_FILE = 4102;

    private boolean dark;
    private LinearLayout grid;
    private LinearLayout filters;
    private TextView note;
    private EditText text;
    private String filter = "";
    private final List<Card> cards = new ArrayList<Card>();
    private final Handler ui = new Handler(Looper.getMainLooper());
    private boolean ticking = false;
    private Uri pendingUri;

    private final class Card {
        Device dev;
        ImageView shot;
        TextView pick;
        boolean selected = true;
        boolean busy = false;
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);

        LinearLayout root = Ui.column(this);
        root.setBackgroundColor(Ui.bg(dark));
        root.setPadding(Ui.dp(this, 14), Ui.dp(this, 8), Ui.dp(this, 14), Ui.dp(this, 10));

        LinearLayout top = Ui.row(this);
        TextView back = Ui.label(this, "‹ 返回", 14.5f, Ui.ACCENT, false);
        back.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 10));
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        top.addView(back);
        top.addView(Ui.label(this, "多设备", 16f, Ui.text(dark), true));
        View grow = new View(this);
        top.addView(grow, new LinearLayout.LayoutParams(0, 1, 1f));
        top.addView(small("刷新", new Runnable() {
            public void run() {
                refreshShots();
            }
        }));
        root.addView(top);

        note = Ui.label(this, "点缩略图进单台控制；长按卡片可设分组。", 11.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.bottomMargin = Ui.dp(this, 8);
        root.addView(note, nlp);

        // 分组筛选
        filters = Ui.row(this);
        filters.setPadding(0, 0, 0, Ui.dp(this, 8));
        root.addView(filters);
        buildFilters(filters);

        // 分组输入
        LinearLayout bar = Ui.row(this);
        bar.setPadding(0, 0, 0, Ui.dp(this, 8));
        text = new EditText(this);
        text.setHint("分组输入：同时打到选中设备的文字");
        text.setHintTextColor(Ui.sub(dark));
        text.setTextColor(Ui.text(dark));
        text.setTextSize(android.util.TypedValue.COMPLEX_UNIT_SP, 13f);
        text.setBackground(Ui.round(Ui.field(dark), Ui.dp(this, 12), Ui.line(dark), 1));
        text.setPadding(Ui.dp(this, 12), Ui.dp(this, 9), Ui.dp(this, 12), Ui.dp(this, 9));
        text.setSingleLine(true);
        bar.addView(text, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        bar.addView(btn("发送", true, new Runnable() {
            public void run() {
                sendText();
            }
        }));
        bar.addView(btn("发文件", false, new Runnable() {
            public void run() {
                pickFile();
            }
        }));
        root.addView(bar);

        ScrollView sc = new ScrollView(this);
        grid = Ui.column(this);
        sc.addView(grid);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
        root.addView(sc, slp);

        setContentView(root);
        buildCards();
        ticking = true;
        tick();
    }

    private TextView small(String s, final Runnable onTap) {
        TextView t = Ui.label(this, s, 12f, Ui.text(dark), false);
        t.setPadding(Ui.dp(this, 10), Ui.dp(this, 7), Ui.dp(this, 10), Ui.dp(this, 7));
        t.setBackground(Ui.round(Ui.cardAlt(dark), Ui.dp(this, 10), Ui.line(dark), 1));
        t.setClickable(true);
        t.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                onTap.run();
            }
        });
        return t;
    }

    private TextView btn(String s, boolean primary, final Runnable onTap) {
        TextView t = primary ? Ui.primaryButton(this, s) : Ui.ghostButton(this, s);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.leftMargin = Ui.dp(this, 8);
        t.setLayoutParams(lp);
        t.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                onTap.run();
            }
        });
        return t;
    }

    // ---------- 分组 ----------

    private static String groupKey(Device d) {
        return "grp_" + d.key();
    }

    private String groupOf(Device d) {
        return getSharedPreferences("yunremote", MODE_PRIVATE).getString(groupKey(d), "");
    }

    private void setGroup(Device d, String g) {
        getSharedPreferences("yunremote", MODE_PRIVATE).edit().putString(groupKey(d), g).apply();
    }

    private List<String> allGroups() {
        List<String> out = new ArrayList<String>();
        for (Device d : Store.devices(this)) {
            String g = groupOf(d);
            if (g != null && g.length() > 0 && !out.contains(g)) out.add(g);
        }
        return out;
    }

    private void buildFilters(LinearLayout filters) {
        filters.removeAllViews();
        List<String> names = new ArrayList<String>();
        names.add("");
        names.addAll(allGroups());
        for (final String g : names) {
            String label = g.length() == 0 ? "全部" : g;
            boolean on = filter.equals(g);
            TextView t = Ui.label(this, label, 12.5f, on ? 0xFFFFFFFF : Ui.text(dark), on);
            t.setPadding(Ui.dp(this, 11), Ui.dp(this, 6), Ui.dp(this, 11), Ui.dp(this, 6));
            t.setBackground(Ui.round(on ? Ui.ACCENT : Ui.cardAlt(dark), Ui.dp(this, 10), Ui.line(dark), 1));
            t.setClickable(true);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.rightMargin = Ui.dp(this, 7);
            t.setLayoutParams(lp);
            t.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    filter = g;
                    buildCards();
                }
            });
            filters.addView(t);
        }
    }

    // ---------- 卡片 ----------

    private void buildCards() {
        grid.removeAllViews();
        cards.clear();
        List<Device> ds = Store.devices(this);
        List<Device> show = new ArrayList<Device>();
        for (Device d : ds) {
            if (filter.length() == 0 || filter.equals(groupOf(d))) show.add(d);
        }
        if (show.size() == 0) {
            grid.addView(Ui.label(this, "这里还没有设备。先在首页添加电脑。", 13f, Ui.sub(dark), false));
        }

        LinearLayout row = null;
        for (int i = 0; i < show.size(); i++) {
            if (i % 2 == 0) {
                row = Ui.row(this);
                row.setPadding(0, 0, 0, Ui.dp(this, 10));
                grid.addView(row);
            }
            row.addView(cardView(show.get(i)), new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            if (i % 2 == 0) {
                // 右半边留个占位，别让单张卡撑满整行
                View pad = new View(this);
                LinearLayout.LayoutParams plp = new LinearLayout.LayoutParams(0,
                        ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
                plp.leftMargin = Ui.dp(this, 10);
                row.addView(pad, plp);
            }
        }
        buildFilters(filters);
    }

    private View cardView(final Device d) {
        final Card c = new Card();
        c.dev = d;

        LinearLayout box = Ui.cardView(this, dark);
        box.setPadding(Ui.dp(this, 10), Ui.dp(this, 10), Ui.dp(this, 10), Ui.dp(this, 10));

        LinearLayout head = Ui.row(this);
        head.addView(Ui.dot(this, true));
        LinearLayout.LayoutParams dlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        dlp.leftMargin = Ui.dp(this, 7);
        TextView nm = Ui.label(this, d.name, 13f, Ui.text(dark), true);
        nm.setSingleLine(true);
        head.addView(nm, dlp);
        View grow = new View(this);
        head.addView(grow, new LinearLayout.LayoutParams(0, 1, 1f));
        c.pick = Ui.label(this, "选中", 11f, Ui.ACCENT, true);
        c.pick.setPadding(Ui.dp(this, 8), Ui.dp(this, 4), Ui.dp(this, 8), Ui.dp(this, 4));
        c.pick.setBackground(Ui.round(Ui.accentSoft(dark), Ui.dp(this, 9), 0, 0));
        head.addView(c.pick);
        box.addView(head);

        FrameLayout holder = new FrameLayout(this);
        holder.setBackgroundColor(0xFF0B0E13);
        LinearLayout.LayoutParams hlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Ui.dp(this, 118));
        hlp.topMargin = Ui.dp(this, 8);
        box.addView(holder, hlp);

        c.shot = new ImageView(this);
        c.shot.setScaleType(ImageView.ScaleType.CENTER_INSIDE);
        c.shot.setLayoutParams(new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        holder.addView(c.shot);

        c.pick.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                c.selected = !c.selected;
                c.pick.setText(c.selected ? "选中" : "未选");
                c.pick.setTextColor(c.selected ? Ui.ACCENT : Ui.sub(dark));
            }
        });
        c.shot.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                Intent i = new Intent(MultiActivity.this, RemoteActivity.class);
                i.putExtra("host", d.host);
                i.putExtra("port", d.port);
                i.putExtra("code", d.code);
                i.putExtra("name", d.name);
                i.putExtra("input", true);
                startActivity(i);
            }
        });
        c.shot.setOnLongClickListener(new View.OnLongClickListener() {
            public boolean onLongClick(View v) {
                askGroup(d);
                return true;
            }
        });
        box.setOnLongClickListener(new View.OnLongClickListener() {
            public boolean onLongClick(View v) {
                askGroup(d);
                return true;
            }
        });

        cards.add(c);
        return box;
    }

    private void askGroup(final Device d) {
        final EditText e = new EditText(this);
        e.setText(groupOf(d));
        e.setHint("分组名，留空＝移出");
        final android.app.Dialog dlg = new android.app.Dialog(this);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 20), Ui.line(dark), 1));
        int p = Ui.dp(this, 18);
        box.setPadding(p, p, p, p);
        box.addView(Ui.label(this, "给「" + d.name + "」设分组", 15f, Ui.text(dark), true));
        e.setTextColor(Ui.text(dark));
        e.setHintTextColor(Ui.sub(dark));
        LinearLayout.LayoutParams elp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        elp.topMargin = Ui.dp(this, 10);
        box.addView(e, elp);
        TextView ok = Ui.primaryButton(this, "保存");
        LinearLayout.LayoutParams olp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        olp.topMargin = Ui.dp(this, 14);
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                setGroup(d, e.getText().toString().trim());
                dlg.dismiss();
                buildCards();
            }
        });
        box.addView(ok, olp);
        dlg.setContentView(box);
        dlg.show();
    }

    // ---------- 缩略图 ----------

    private void tick() {
        if (!ticking) return;
        refreshShots();
        ui.postDelayed(new Runnable() {
            public void run() {
                tick();
            }
        }, 3000);
    }

    private void refreshShots() {
        for (final Card c : cards) {
            if (c.busy) continue;
            c.busy = true;
            new Thread(new Runnable() {
                public void run() {
                    final Bitmap bm = fetchShot(c.dev);
                    ui.post(new Runnable() {
                        public void run() {
                            c.busy = false;
                            if (bm != null) c.shot.setImageBitmap(bm);
                        }
                    });
                }
            }, "shot").start();
        }
    }

    private Bitmap fetchShot(Device d) {
        HttpURLConnection c = null;
        try {
            String u = "http://" + d.host + ":" + d.port + "/api/rd/shot?code="
                    + URLEncoder.encode(d.code == null ? "" : d.code, "UTF-8") + "&w=360&q=45&t=" + System.currentTimeMillis();
            c = (HttpURLConnection) new URL(u).openConnection();
            c.setConnectTimeout(4000);
            c.setReadTimeout(8000);
            InputStream in = c.getInputStream();
            if (c.getResponseCode() != 200) {
                in.close();
                return null;
            }
            Bitmap bm = BitmapFactory.decodeStream(in);
            in.close();
            return bm;
        } catch (Exception e) {
            return null;
        } finally {
            if (c != null) c.disconnect();
        }
    }

    // ---------- 分组输入 ----------

    private void sendText() {
        final String s = text.getText().toString();
        if (s.trim().length() == 0) {
            Ui.toast(this, "先输入要发送的文字");
            return;
        }
        final List<Device> targets = new ArrayList<Device>();
        for (Card c : cards) if (c.selected) targets.add(c.dev);
        if (targets.size() == 0) {
            Ui.toast(this, "至少选中一台设备");
            return;
        }
        Ui.confirm(this, "分组输入", "把这段文字同时打进 " + targets.size() + " 台设备？", "发送", false,
                new Runnable() {
                    public void run() {
                        note.setText("正在发送到 " + targets.size() + " 台…");
                        new Thread(new Runnable() {
                            public void run() {
                                int okn = 0;
                                StringBuilder bad = new StringBuilder();
                                for (Device d : targets) {
                                    String err = postKey(d, s);
                                    if (err == null) okn++;
                                    else bad.append(d.name).append("：").append(err).append("；");
                                }
                                final int fOk = okn;
                                final String fBad = bad.toString();
                                ui.post(new Runnable() {
                                    public void run() {
                                        note.setText("已发到 " + fOk + " 台" + (fBad.length() > 0 ? "；失败：" + fBad : ""));
                                    }
                                });
                            }
                        }, "multi-key").start();
                    }
                });
    }

    private String postKey(Device d, String s) {
        HttpURLConnection c = null;
        try {
            String u = "http://" + d.host + ":" + d.port + "/api/multi/key";
            JSONObject body = new JSONObject();
            body.put("codes", new org.json.JSONArray().put(d.code == null ? "" : d.code));
            body.put("text", s);
            body.put("enter", true);
            c = (HttpURLConnection) new URL(u).openConnection();
            c.setRequestMethod("POST");
            c.setConnectTimeout(6000);
            c.setReadTimeout(15000);
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/json");
            OutputStream os = c.getOutputStream();
            os.write(body.toString().getBytes("UTF-8"));
            os.close();
            if (c.getResponseCode() != 200) return "HTTP " + c.getResponseCode();
            return null;
        } catch (Exception e) {
            return Net.human("http://" + d.host + ":" + d.port, e);
        } finally {
            if (c != null) c.disconnect();
        }
    }

    // ---------- 批量分发 ----------

    private void pickFile() {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        i.addCategory(Intent.CATEGORY_OPENABLE);
        i.setType("*/*");
        try {
            startActivityForResult(i, REQ_FILE);
        } catch (Exception e) {
            Ui.toast(this, "这台手机没有文件选择器");
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req != REQ_FILE || res != RESULT_OK || data == null || data.getData() == null) return;
        final Uri uri = data.getData();
        final List<Device> targets = new ArrayList<Device>();
        for (Card c : cards) if (c.selected) targets.add(c.dev);
        if (targets.size() == 0) {
            Ui.toast(this, "至少选中一台设备");
            return;
        }
        final EditText e = new EditText(this);
        e.setText("C:\\Users\\Public");
        final android.app.Dialog dlg = new android.app.Dialog(this);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 20), Ui.line(dark), 1));
        int p = Ui.dp(this, 18);
        box.setPadding(p, p, p, p);
        box.addView(Ui.label(this, "分发到 " + targets.size() + " 台设备的哪个目录？", 15f, Ui.text(dark), true));
        e.setTextColor(Ui.text(dark));
        LinearLayout.LayoutParams elp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        elp.topMargin = Ui.dp(this, 10);
        box.addView(e, elp);
        TextView ok = Ui.primaryButton(this, "开始分发");
        LinearLayout.LayoutParams olp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        olp.topMargin = Ui.dp(this, 14);
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
                uploadTo(uri, targets, e.getText().toString().trim());
            }
        });
        box.addView(ok, olp);
        dlg.setContentView(box);
        dlg.show();
    }

    private void uploadTo(final Uri uri, final List<Device> targets, final String dir) {
        note.setText("正在分发给 " + targets.size() + " 台…");
        new Thread(new Runnable() {
            public void run() {
                byte[] data = null;
                String name = "file.bin";
                try {
                    InputStream in = getContentResolver().openInputStream(uri);
                    ByteArrayOutputStream bo = new ByteArrayOutputStream();
                    byte[] b = new byte[8192];
                    int n;
                    while ((n = in.read(b)) > 0) bo.write(b, 0, n);
                    in.close();
                    data = bo.toByteArray();
                    String last = uri.getLastPathSegment();
                    if (last != null) {
                        int idx = last.lastIndexOf('/');
                        name = idx >= 0 ? last.substring(idx + 1) : last;
                    }
                } catch (Exception e) {
                    final String m = String.valueOf(e.getMessage());
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText("读不到这个文件：" + m);
                        }
                    });
                    return;
                }
                int okn = 0;
                StringBuilder bad = new StringBuilder();
                for (Device d : targets) {
                    String err = putFile(d, dir, name, data);
                    if (err == null) okn++;
                    else bad.append(d.name).append("：").append(err).append("；");
                }
                final int fOk = okn;
                final String fBad = bad.toString();
                ui.post(new Runnable() {
                    public void run() {
                        note.setText("分发完成：成功 " + fOk + " 台" + (fBad.length() > 0 ? "；失败：" + fBad : ""));
                    }
                });
            }
        }, "multi-file").start();
    }

    private String putFile(Device d, String dir, String name, byte[] data) {
        HttpURLConnection c = null;
        try {
            String u = "http://" + d.host + ":" + d.port + "/api/xfer/upload?dir="
                    + URLEncoder.encode(dir, "UTF-8") + "&name=" + URLEncoder.encode(name, "UTF-8");
            c = (HttpURLConnection) new URL(u).openConnection();
            c.setRequestMethod("POST");
            c.setConnectTimeout(8000);
            c.setReadTimeout(600000);
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/octet-stream");
            OutputStream os = c.getOutputStream();
            os.write(data);
            os.flush();
            os.close();
            return c.getResponseCode() == 200 ? null : "HTTP " + c.getResponseCode();
        } catch (Exception e) {
            return Net.human("http://" + d.host + ":" + d.port, e);
        } finally {
            if (c != null) c.disconnect();
        }
    }

    @Override
    protected void onDestroy() {
        ticking = false;
        if (ui != null) ui.removeCallbacksAndMessages(null);
        super.onDestroy();
    }
}
