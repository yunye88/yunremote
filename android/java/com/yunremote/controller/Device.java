package com.yunremote.controller;

import org.json.JSONException;
import org.json.JSONObject;

/** 一台被控电脑：地址 + 访问码，名字可以在 App 里改。 */
public final class Device {
    public String name;
    public String host;
    public int port = 8899;
    public String code = "";
    public long lastAt;

    public Device() {
    }

    public Device(String name, String host, int port, String code) {
        this.name = name;
        this.host = host;
        this.port = port;
        this.code = code;
    }

    public String key() {
        return host + ":" + port;
    }

    public String addr() {
        return host + ":" + port;
    }

    public JSONObject toJson() {
        JSONObject o = new JSONObject();
        try {
            o.put("name", name == null ? "" : name);
            o.put("host", host);
            o.put("port", port);
            o.put("code", code == null ? "" : code);
            o.put("last", lastAt);
        } catch (JSONException ignored) {
        }
        return o;
    }

    public static Device fromJson(JSONObject o) {
        Device d = new Device();
        d.name = o.optString("name", "");
        d.host = o.optString("host", "");
        d.port = o.optInt("port", 8899);
        d.code = o.optString("code", "");
        d.lastAt = o.optLong("last", 0);
        if (d.name.length() == 0) d.name = d.host;
        return d;
    }
}
