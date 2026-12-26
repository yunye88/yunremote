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
}
