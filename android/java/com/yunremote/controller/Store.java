package com.yunremote.controller;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;

/** 本地存储：设备清单与外观偏好，只存在手机里，不上传。 */
public final class Store {

    private static final String PREF = "yunremote";
    private static final String K_DEVICES = "devices";
    private static final String K_THEME = "theme";
    private static final String K_ACCT_URL = "acct_url";
    private static final String K_ACCT_TOKEN = "acct_token";
    private static final String K_ACCT_USER = "acct_user";
    private static final String K_ACCT_ROLE = "acct_role";
    private static final String K_GATE_SKIP = "gate_skip";
    private static final String K_LOGS = "logs";

    private Store() {
    }

    private static SharedPreferences sp(Context c) {
        return c.getApplicationContext().getSharedPreferences(PREF, Context.MODE_PRIVATE);
    }

    public static List<Device> devices(Context c) {
        List<Device> out = new ArrayList<Device>();
        String raw = sp(c).getString(K_DEVICES, "[]");
        try {
            JSONArray arr = new JSONArray(raw);
            for (int i = 0; i < arr.length(); i++) {
                JSONObject o = arr.optJSONObject(i);
                if (o == null) continue;
                Device d = Device.fromJson(o);
                if (d.host == null || d.host.length() == 0) continue;
                out.add(d);
            }
        } catch (Exception ignored) {
        }
        Collections.sort(out, new Comparator<Device>() {
            public int compare(Device a, Device b) {
                return Long.compare(b.lastAt, a.lastAt);
            }
        });
        return out;
    }

    public static void saveDevices(Context c, List<Device> list) {
        JSONArray arr = new JSONArray();
        for (Device d : list) arr.put(d.toJson());
        sp(c).edit().putString(K_DEVICES, arr.toString()).apply();
    }

    /** 同一个地址只留一条，最近用过的排最前。 */
    public static void upsert(Context c, Device dev) {
        List<Device> list = devices(c);
        List<Device> next = new ArrayList<Device>();
        next.add(dev);
        for (Device d : list) {
            if (d.host.equals(dev.host) && d.port == dev.port) continue;
            next.add(d);
        }
        saveDevices(c, next);
    }

    public static void remove(Context c, Device dev) {
        List<Device> list = devices(c);
        List<Device> next = new ArrayList<Device>();
        for (Device d : list) {
            if (d.host.equals(dev.host) && d.port == dev.port) continue;
            next.add(d);
        }
        saveDevices(c, next);
    }

    public static void clearDevices(Context c) {
        sp(c).edit().putString(K_DEVICES, "[]").apply();
    }

    /** follow / light / dark */
    public static String themeMode(Context c) {
        return sp(c).getString(K_THEME, "follow");
    }

    public static void setThemeMode(Context c, String mode) {
        sp(c).edit().putString(K_THEME, mode).apply();
    }

    // ---------- 账号（4.0）----------
    // 手机里只留节点地址和令牌，口令一个字都不存。

    /** 默认节点地址：跟桌面端用的那台飞牛保持一致，之后可在「账号」页改。 */
    public static String acctUrl(Context c) {
        String v = sp(c).getString(K_ACCT_URL, "");
        if (v == null) v = "";
        return v;
    }

    public static void setAcctUrl(Context c, String url) {
        sp(c).edit().putString(K_ACCT_URL, url == null ? "" : url.trim()).apply();
    }

    public static String acctToken(Context c) {
        String v = sp(c).getString(K_ACCT_TOKEN, "");
        return v == null ? "" : v;
    }

    public static String acctUser(Context c) {
        String v = sp(c).getString(K_ACCT_USER, "");
        return v == null ? "" : v;
    }

    public static String acctRole(Context c) {
        String v = sp(c).getString(K_ACCT_ROLE, "");
        return v == null ? "" : v;
    }

    public static void setAcct(Context c, String token, String user, String role) {
        sp(c).edit()
                .putString(K_ACCT_TOKEN, token == null ? "" : token)
                .putString(K_ACCT_USER, user == null ? "" : user)
                .putString(K_ACCT_ROLE, role == null ? "" : role)
                .apply();
    }

    public static void clearAcct(Context c) {
        sp(c).edit()
                .remove(K_ACCT_TOKEN)
                .remove(K_ACCT_USER)
                .remove(K_ACCT_ROLE)
                .apply();
    }

    /** 启动登录门：用户点了「以后再说」就记住，不再每次拦。 */
    public static boolean gateSkipped(Context c) {
        return sp(c).getBoolean(K_GATE_SKIP, false);
    }

    public static void setGateSkipped(Context c, boolean skip) {
        sp(c).edit().putBoolean(K_GATE_SKIP, skip).apply();
    }

    // ---------- 操作记录 ----------
    // 只记在本机，不上传；每台设备只留最近 12 条。

    public static void addLog(Context c, String deviceKey, String text) {
        JSONArray arr = readLogs(c);
        JSONArray next = new JSONArray();
        JSONObject o = new JSONObject();
        try {
            o.put("k", deviceKey == null ? "" : deviceKey);
            o.put("t", text == null ? "" : text);
            o.put("at", System.currentTimeMillis());
            next.put(o);
        } catch (Exception ignored) {
        }
        for (int i = 0; i < arr.length() && next.length() < 120; i++) {
            JSONObject old = arr.optJSONObject(i);
            if (old == null) continue;
            if (deviceKey != null && deviceKey.equals(old.optString("k"))) {
                int same = 0;
                for (int j = 1; j < next.length(); j++) {
                    if (deviceKey.equals(next.optJSONObject(j).optString("k"))) same++;
                }
                if (same >= 12) continue;
            }
            try {
                next.put(old);
            } catch (Exception ignored) {
            }
        }
        sp(c).edit().putString(K_LOGS, next.toString()).apply();
    }

    public static JSONArray logs(Context c, String deviceKey) {
        JSONArray all = readLogs(c);
        JSONArray out = new JSONArray();
        for (int i = 0; i < all.length(); i++) {
            JSONObject o = all.optJSONObject(i);
            if (o == null) continue;
            if (deviceKey != null && !deviceKey.equals(o.optString("k"))) continue;
            try {
                out.put(o);
            } catch (Exception ignored) {
            }
        }
        return out;
    }

    public static void clearLogs(Context c, String deviceKey) {
        JSONArray all = readLogs(c);
        JSONArray next = new JSONArray();
        for (int i = 0; i < all.length(); i++) {
            JSONObject o = all.optJSONObject(i);
            if (o == null) continue;
            if (deviceKey != null && deviceKey.equals(o.optString("k"))) continue;
            try {
                next.put(o);
            } catch (Exception ignored) {
            }
        }
        sp(c).edit().putString(K_LOGS, next.toString()).apply();
    }

    private static JSONArray readLogs(Context c) {
        String raw = sp(c).getString(K_LOGS, "[]");
        try {
            return new JSONArray(raw);
        } catch (Exception e) {
            return new JSONArray();
        }
    }
}
