package com.yunremote.controller;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.view.ViewGroup;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;

/**
 * 双窗格文件：上面是电脑的盘，下面是手机的目录，长按/点按就把文件搬到对面那格。
 *
 * <p>手机侧只能用应用自己的目录（外部存储根目录从 Android 11 起没有全盘权限），
 * 所以「下载」落在 /sdcard/Android/data/包名/files，界面顶部会把真实路径写清楚。
 *
 * <p>桌面端两栏是左右并排；手机竖屏并排会挤成两条缝，改成上下两格，功能一样。
 */
public final class FileActivity extends Activity {

    private String host = "";
    private int port = 8899;
    private String code = "";
    private String devName = "";

    private boolean dark;
    private LinearLayout pcList, phList;
    private TextView pcPathText, phPathText, note;
    private String pcPath = "";
    private String pcParent = "";
    private String phPath = "";
    private File phRoot;
    private final Handler ui = new Handler(Looper.getMainLooper());

    public static void open(Activity from, String host, int port, String code, String name) {
        Intent i = new Intent(from, FileActivity.class);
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
        phRoot = getExternalFilesDir(null);
        if (phRoot == null) phRoot = getFilesDir();
        phPath = phRoot.getAbsolutePath();

        dark = Ui.dark(this);
        Ui.systemBars(this, dark);

        LinearLayout root = Ui.column(this);
        root.setBackgroundColor(Ui.bg(dark));
        root.setPadding(Ui.dp(this, 12), Ui.dp(this, 8), Ui.dp(this, 12), Ui.dp(this, 10));

        LinearLayout top = Ui.row(this);
        TextView back = Ui.label(this, "‹ 返回", 14.5f, Ui.ACCENT, false);
        back.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 10));
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        top.addView(back);
        top.addView(Ui.label(this, "远程文件", 16f, Ui.text(dark), true));
        View grow = new View(this);
        top.addView(grow, new LinearLayout.LayoutParams(0, 1, 1f));
        TextView rf = Ui.label(this, "刷新", 12.5f, Ui.ACCENT, false);
        rf.setPadding(Ui.dp(this, 8), Ui.dp(this, 8), Ui.dp(this, 4), Ui.dp(this, 8));
        rf.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                loadPc(pcPath);
                loadPh(phPath);
            }
        });
        top.addView(rf);
        root.addView(top);

        note = Ui.label(this, "点目录进入；点文件在对面那格落地；长按可新建文件夹。", 11.5f, Ui.sub(dark), false);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.bottomMargin = Ui.dp(this, 8);
        root.addView(note, nlp);

        // 上面：电脑
        LinearLayout pcBox = Ui.cardView(this, dark);
        LinearLayout pcHead = Ui.row(this);
        pcHead.addView(Ui.label(this, devName, 12.5f, Ui.text(dark), true));
        View g2 = new View(this);
        pcHead.addView(g2, new LinearLayout.LayoutParams(0, 1, 1f));
        TextView pcUp = Ui.label(this, "↑ 上级", 12f, Ui.ACCENT, false);
        pcUp.setPadding(Ui.dp(this, 8), 0, Ui.dp(this, 8), 0);
        pcUp.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                if (pcParent != null && pcParent.length() > 0) loadPc(pcParent);
            }
        });
        pcHead.addView(pcUp);
        TextView pcMk = Ui.label(this, "＋新建", 12f, Ui.ACCENT, false);
        pcMk.setPadding(Ui.dp(this, 8), 0, 0, 0);
        pcMk.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                mkdirOnPc();
            }
        });
        pcHead.addView(pcMk);
        pcBox.addView(pcHead);
        pcPathText = Ui.label(this, "…", 11f, Ui.sub(dark), false);
        pcPathText.setSingleLine(true);
        LinearLayout.LayoutParams plp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        plp.topMargin = Ui.dp(this, 4);
        pcBox.addView(pcPathText, plp);
        ScrollView pcScroll = new ScrollView(this);
        pcList = Ui.column(this);
        pcScroll.addView(pcList);
        LinearLayout.LayoutParams pslp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
        pslp.topMargin = Ui.dp(this, 6);
        pcBox.addView(pcScroll, pslp);
        root.addView(pcBox, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        // 中间：搬运按钮
        LinearLayout mid = Ui.row(this);
        mid.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        mid.addView(Ui.label(this, "双向传输", 11.5f, Ui.sub(dark), false));
        View g3 = new View(this);
        mid.addView(g3, new LinearLayout.LayoutParams(0, 1, 1f));
        TextView pick = Ui.ghostButton(this, "选手机文件上传");
        pick.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                pickUpload();
            }
        });
        mid.addView(pick);
        root.addView(mid);

        // 下面：手机
        LinearLayout phBox = Ui.cardView(this, dark);
        LinearLayout phHead = Ui.row(this);
        phHead.addView(Ui.label(this, "本机", 12.5f, Ui.text(dark), true));
        View g4 = new View(this);
        phHead.addView(g4, new LinearLayout.LayoutParams(0, 1, 1f));
        TextView phUp = Ui.label(this, "↑ 上级", 12f, Ui.ACCENT, false);
        phUp.setPadding(Ui.dp(this, 8), 0, Ui.dp(this, 8), 0);
        phUp.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                File p = new File(phPath).getParentFile();
                if (p != null) loadPh(p.getAbsolutePath());
            }
        });
        phHead.addView(phUp);
        TextView phMk = Ui.label(this, "＋新建", 12f, Ui.ACCENT, false);
        phMk.setPadding(Ui.dp(this, 8), 0, 0, 0);
        phMk.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                mkdirOnPhone();
            }
        });
        phHead.addView(phMk);
        phBox.addView(phHead);
        phPathText = Ui.label(this, "…", 11f, Ui.sub(dark), false);
        phPathText.setSingleLine(true);
        LinearLayout.LayoutParams phlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        phlp.topMargin = Ui.dp(this, 4);
        phBox.addView(phPathText, phlp);
        ScrollView phScroll = new ScrollView(this);
        phList = Ui.column(this);
        phScroll.addView(phList);
        LinearLayout.LayoutParams phslp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
        phslp.topMargin = Ui.dp(this, 6);
        phBox.addView(phScroll, phslp);
        root.addView(phBox, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        setContentView(root);
        loadPh(phPath);
        loadPc("");
    }

    private String base() {
        return "http://" + host + ":" + port;
    }

    // ---------- 电脑侧 ----------

    private void loadPc(final String path) {
        pcPathText.setText(path.length() == 0 ? "正在读盘符…" : path);
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    String u = base() + "/api/xfer/list?code=" + URLEncoder.encode(code, "UTF-8")
                            + "&path=" + URLEncoder.encode(path, "UTF-8");
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setConnectTimeout(8000);
                    c.setReadTimeout(25000);
                    InputStream in = c.getInputStream();
                    String text = readAll(in);
                    in.close();
                    final JSONObject o = new JSONObject(text.length() == 0 ? "{}" : text);
                    ui.post(new Runnable() {
                        public void run() {
                            renderPc(o);
                        }
                    });
                } catch (Exception e) {
                    final String m = Net.human(base(), e);
                    ui.post(new Runnable() {
                        public void run() {
                            pcPathText.setText(m);
                        }
                    });
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "pc-list").start();
    }

    private void renderPc(JSONObject o) {
        pcList.removeAllViews();
        if (!o.optBoolean("ok", false)) {
            pcPathText.setText("读不了：" + o.optString("error", "通道没通"));
            return;
        }
        JSONObject list = o.optJSONObject("list");
        if (list == null) {
            pcPathText.setText("返回格式不对");
            return;
        }
        pcPath = list.optString("path", "");
        pcParent = list.optString("parent", "");
        pcPathText.setText(pcPath.length() == 0 ? "（盘符）" : pcPath);
        JSONArray roots = list.optJSONArray("roots");
        if (roots != null && roots.length() > 0 && pcPath.length() == 0) {
            for (int i = 0; i < roots.length(); i++) {
                final String r = roots.optString(i, "");
                if (r.length() == 0) continue;
                pcList.addView(row(r.endsWith("\\") ? r : r + "\\", true, -1, new Runnable() {
                    public void run() {
                        loadPc(r);
                    }
                }, null));
            }
        }
        JSONArray es = list.optJSONArray("entries");
        if (es != null) {
            for (int i = 0; i < es.length(); i++) {
                JSONObject e = es.optJSONObject(i);
                if (e == null) continue;
                final String nm = e.optString("name", "");
                final boolean isDir = e.optBoolean("dir", false);
                final long size = e.optLong("size", 0);
                if (nm.length() == 0) continue;
                pcList.addView(row(nm, isDir, size, new Runnable() {
                    public void run() {
                        if (isDir) loadPc(joinPc(pcPath, nm));
                        else downloadTo(nm);
                    }
                }, new Runnable() {
                    public void run() {
                        if (isDir) downloadTo(nm);
                        else downloadTo(nm);
                    }
                }));
            }
        }
        if (pcList.getChildCount() == 0) {
            pcList.addView(Ui.label(this, "这个目录是空的", 12.5f, Ui.sub(dark), false));
        }
    }

    private void mkdirOnPc() {
        final EditText e = new EditText(this);
        e.setHint("新文件夹名");
        dialog("在电脑上新建文件夹", e, new Runnable() {
            public void run() {
                String nm = e.getText().toString().trim();
                if (nm.length() == 0) return;
                post(base() + "/api/xfer/mkdir?code=" + enc(code) + "&path="
                        + enc(joinPc(pcPath, nm)), null, new Runnable() {
                    public void run() {
                        loadPc(pcPath);
                    }
                });
            }
        });
    }

    private void downloadTo(final String nameOrDir) {
        final String remote = joinPc(pcPath, nameOrDir);
        note.setText("正在从电脑取 " + nameOrDir + " …");
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    String u = base() + "/api/xfer/download?code=" + enc(code) + "&path=" + enc(remote);
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setConnectTimeout(8000);
                    c.setReadTimeout(600000);
                    InputStream in = c.getInputStream();
                    File target = new File(phPath, nameOrDir);
                    FileOutputStream fo = new FileOutputStream(target);
                    byte[] buf = new byte[65536];
                    long total = 0;
                    int n;
                    while ((n = in.read(buf)) > 0) {
                        fo.write(buf, 0, n);
                        total += n;
                    }
                    fo.close();
                    in.close();
                    final String msg = "已到本机：" + nameOrDir + "（" + mb(total) + "）";
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText(msg);
                            loadPh(phPath);
                        }
                    });
                } catch (Exception e) {
                    final String m = "下载失败：" + Net.human(base(), e);
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText(m);
                        }
                    });
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "download").start();
    }

    // ---------- 手机侧 ----------

    private void loadPh(String path) {
        phPath = path;
        phPathText.setText(path);
        phList.removeAllViews();
        File dir = new File(path);
        File[] fs = dir.listFiles();
        if (fs == null) {
            phList.addView(Ui.label(this, "读不了这个目录", 12.5f, Ui.sub(dark), false));
            return;
        }
        List<File> dirs = new ArrayList<File>();
        List<File> files = new ArrayList<File>();
        for (File f : fs) {
            if (f.isDirectory()) dirs.add(f);
            else files.add(f);
        }
        for (final File f : dirs) {
            phList.addView(row(f.getName() + "/", true, -1, new Runnable() {
                public void run() {
                    loadPh(f.getAbsolutePath());
                }
            }, new Runnable() {
                public void run() {
                    uploadFile(f, f.getName());
                }
            }));
        }
        for (final File f : files) {
            phList.addView(row(f.getName(), false, f.length(), new Runnable() {
                public void run() {
                    uploadFile(f, f.getName());
                }
            }, new Runnable() {
                public void run() {
                    uploadFile(f, f.getName());
                }
            }));
        }
        if (phList.getChildCount() == 0) {
            phList.addView(Ui.label(this, "这个目录是空的。下载的文件会落在这里。", 12.5f, Ui.sub(dark), false));
        }
    }

    private void mkdirOnPhone() {
        final EditText e = new EditText(this);
        e.setHint("新文件夹名");
        dialog("在本机新建文件夹", e, new Runnable() {
            public void run() {
                String nm = e.getText().toString().trim();
                if (nm.length() == 0) return;
                File f = new File(phPath, nm);
                boolean ok = f.mkdirs();
                note.setText(ok ? "已新建 " + nm : "新建失败");
                loadPh(phPath);
            }
        });
    }

    private void uploadFile(final File f, final String name) {
        note.setText("正在上传 " + name + " 到电脑…");
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    long size = f.length();
                    String u = base() + "/api/xfer/upload?code=" + enc(code)
                            + "&dir=" + enc(pcPath) + "&name=" + enc(name);
                    c = (HttpURLConnection) new URL(u).openConnection();
                    c.setRequestMethod("POST");
                    c.setConnectTimeout(8000);
                    c.setReadTimeout(1800000);
                    c.setDoOutput(true);
                    c.setFixedLengthStreamingMode((int) Math.min(Integer.MAX_VALUE, size));
                    c.setRequestProperty("Content-Type", "application/octet-stream");
                    OutputStream os = c.getOutputStream();
                    InputStream in = new java.io.FileInputStream(f);
                    byte[] buf = new byte[65536];
                    int n;
                    while ((n = in.read(buf)) > 0) os.write(buf, 0, n);
                    in.close();
                    os.flush();
                    os.close();
                    InputStream rs = c.getInputStream();
                    String text = readAll(rs);
                    rs.close();
                    JSONObject o = new JSONObject(text.length() == 0 ? "{}" : text);
                    final boolean ok = o.optBoolean("ok", false);
                    final String err = o.optString("error", "");
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText(ok ? "已传到电脑：" + name + " → " + pcPath
                                    : "上传失败：" + (err.length() > 0 ? err : "对端没回应"));
                            if (ok) loadPc(pcPath);
                        }
                    });
                } catch (Exception e) {
                    final String m = "上传失败：" + Net.human(base(), e);
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText(m);
                        }
                    });
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "upload").start();
    }

    private static final int REQ_PICK = 4301;

    private void pickUpload() {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        i.addCategory(Intent.CATEGORY_OPENABLE);
        i.setType("*/*");
        try {
            startActivityForResult(i, REQ_PICK);
        } catch (Exception e) {
            Ui.toast(this, "这台手机没有文件选择器");
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req != REQ_PICK || res != RESULT_OK || data == null || data.getData() == null) return;
        final android.net.Uri uri = data.getData();
        new Thread(new Runnable() {
            public void run() {
                try {
                    String name = "file.bin";
                    String last = uri.getLastPathSegment();
                    if (last != null) {
                        int idx = last.lastIndexOf('/');
                        name = idx >= 0 ? last.substring(idx + 1) : last;
                    }
                    File tmp = new File(getCacheDir(), "up-" + System.currentTimeMillis());
                    InputStream in = getContentResolver().openInputStream(uri);
                    FileOutputStream fo = new FileOutputStream(tmp);
                    byte[] b = new byte[65536];
                    int n;
                    while ((n = in.read(b)) > 0) fo.write(b, 0, n);
                    in.close();
                    fo.close();
                    final File f = tmp;
                    final String nm = name;
                    ui.post(new Runnable() {
                        public void run() {
                            uploadFile(f, nm);
                        }
                    });
                } catch (Exception e) {
                    final String m = "读不到这个文件：" + e.getMessage();
                    ui.post(new Runnable() {
                        public void run() {
                            note.setText(m);
                        }
                    });
                }
            }
        }, "pick").start();
    }

    // ---------- 小工具 ----------

    private View row(String name, boolean isDir, long size, final Runnable onTap, final Runnable onLong) {
        LinearLayout r = Ui.row(this);
        r.setPadding(Ui.dp(this, 4), Ui.dp(this, 9), Ui.dp(this, 4), Ui.dp(this, 9));
        r.addView(Ui.label(this, isDir ? "▸" : "·", 13f, isDir ? Ui.ACCENT : Ui.sub(dark), false));
        TextView nm = Ui.label(this, name, 13f, Ui.text(dark), isDir);
        nm.setSingleLine(true);
        nm.setPadding(Ui.dp(this, 8), 0, Ui.dp(this, 8), 0);
        r.addView(nm, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        if (size >= 0) r.addView(Ui.label(this, mb(size), 10.5f, Ui.sub(dark), false));
        r.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                onTap.run();
            }
        });
        r.setOnLongClickListener(new View.OnLongClickListener() {
            public boolean onLongClick(View v) {
                if (onLong != null) onLong.run();
                return true;
            }
        });
        return r;
    }

    private void dialog(String title, EditText e, final Runnable onOk) {
        final android.app.Dialog dlg = new android.app.Dialog(this);
        LinearLayout box = Ui.column(this);
        box.setBackground(Ui.round(Ui.card(dark), Ui.dp(this, 20), Ui.line(dark), 1));
        int p = Ui.dp(this, 18);
        box.setPadding(p, p, p, p);
        box.addView(Ui.label(this, title, 15f, Ui.text(dark), true));
        e.setTextColor(Ui.text(dark));
        e.setHintTextColor(Ui.sub(dark));
        LinearLayout.LayoutParams elp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        elp.topMargin = Ui.dp(this, 10);
        box.addView(e, elp);
        TextView ok = Ui.primaryButton(this, "确定");
        LinearLayout.LayoutParams olp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        olp.topMargin = Ui.dp(this, 14);
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
                onOk.run();
            }
        });
        box.addView(ok, olp);
        dlg.setContentView(box);
        dlg.show();
    }

    private void post(final String url, final byte[] body, final Runnable done) {
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    c = (HttpURLConnection) new URL(url).openConnection();
                    c.setRequestMethod("POST");
                    c.setConnectTimeout(8000);
                    c.setReadTimeout(20000);
                    c.setDoOutput(true);
                    OutputStream os = c.getOutputStream();
                    if (body != null) os.write(body);
                    os.close();
                    c.getResponseCode();
                } catch (Exception ignored) {
                } finally {
                    if (c != null) c.disconnect();
                }
                if (done != null) ui.post(done);
            }
        }, "post").start();
    }

    private static String enc(String s) {
        try {
            return URLEncoder.encode(s == null ? "" : s, "UTF-8");
        } catch (Exception e) {
            return "";
        }
    }

    private static String joinPc(String dir, String name) {
        if (dir == null) dir = "";
        if (dir.length() == 0) return name;
        if (dir.endsWith("\\") || dir.endsWith("/")) return dir + name;
        return dir + "\\" + name;
    }

    private static String mb(long n) {
        if (n < 1024) return n + " B";
        if (n < 1048576) return String.format("%.1f KB", n / 1024.0);
        if (n < 1073741824L) return String.format("%.1f MB", n / 1048576.0);
        return String.format("%.2f GB", n / 1073741824.0);
    }

    private static String readAll(InputStream in) throws Exception {
        if (in == null) return "";
        ByteArrayOutputStream bo = new ByteArrayOutputStream();
        byte[] b = new byte[8192];
        int n;
        while ((n = in.read(b)) > 0) bo.write(b, 0, n);
        return new String(bo.toByteArray(), "UTF-8");
    }
}
