package com.easytier.jni;

/**
 * 组网内核（EasyTier）原生接口。
 *
 * <p>声明与 {@code libeasytier_android_jni.so} 里的导出符号一一对应，包名和类名都不能改：
 * 原生侧按 {@code Java_com_easytier_jni_EasyTierJNI_<方法>} 查找入口。错误信息通过
 * {@link #getLastError()} 取，失败时也会抛 RuntimeException。
 */
public final class EasyTierJNI {

    static {
        System.loadLibrary("easytier_android_jni");
    }

    private EasyTierJNI() {
    }

    /** 校验 TOML 配置，不改动任何实例。0 = 通过，-1 = 失败。 */
    public static native int parseConfig(String config);

    /** 按 TOML 配置启动一个本地网络实例。0 = 成功，-1 = 失败。 */
    public static native int runNetworkInstance(String config);

    /** 把安卓 VpnService 建好的 TUN 描述符交给指定实例。0 = 成功，-1 = 失败。 */
    public static native int setTunFd(String instanceName, int fd);

    /** 只保留列出的实例，其余停掉；传 null 或空数组表示全停。 */
    public static native int retainNetworkInstance(String[] instanceNames);

    /** 停掉指定名字的实例，名字不存在时什么也不做。 */
    public static native int deleteNetworkInstance(String instanceName);

    /** 已运行实例的详细信息，返回 JSON 字符串。 */
    public static native String collectNetworkInfos(int maxLength);

    /** 已运行实例的名字与 ID，返回 JSON 字符串。 */
    public static native String listInstances(int maxLength);

    /** 调一层已开放的 RPC 服务，payload 与返回值都是 protobuf JSON。 */
    public static native String callJsonRpc(String serviceName, String methodName,
                                            String domainName, String payloadJson);

    /** 当前线程最后一次错误，没有错误时返回 null。 */
    public static native String getLastError();
}
