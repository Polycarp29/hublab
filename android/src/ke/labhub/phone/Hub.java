package ke.labhub.phone;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;

import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

/** How this phone talks to its hub: always encrypted, and only with that hub. */
final class Hub {
    /** The hub doesn't know this phone any more. */
    static final class Removed extends IOException {
        Removed() { super("This phone was removed from labhub."); }
    }

    private static SharedPreferences prefs(Context c) { return c.getSharedPreferences("hub", Context.MODE_PRIVATE); }

    static boolean joined(Context c) { return !prefs(c).getString("secret", "").isEmpty(); }

    static String get(Context c, String key) { return prefs(c).getString(key, ""); }

    static void set(Context c, String key, String value) { prefs(c).edit().putString(key, value).apply(); }

    static void forget(Context c) { prefs(c).edit().clear().commit(); }

    /** Trades a one-time code for this phone's own secret. The hub must hold the certificate the link told of. */
    static void join(Context c, String[] hubs, String caHash, String code) throws Exception {
        Exception last = new IOException("The link has no address in it.");
        for (String hub : hubs) {
            if (!hub.startsWith("https://")) continue;
            try {
                byte[] ca = fetchCA(hub);
                if (!hex(MessageDigest.getInstance("SHA-256").digest(der(ca))).equalsIgnoreCase(caHash)) {
                    throw new IOException("Something else answered instead of your labhub. Not connecting.");
                }
                String pem = new String(ca, StandardCharsets.US_ASCII);
                JSONObject in = new JSONObject().put("token", code).put("model", Report.model());
                JSONObject out = call(hub + "/api/v1/phone/enroll", pem, null, in);
                SharedPreferences.Editor e = prefs(c).edit();
                e.putString("ca", pem).putString("secret", out.getString("secret")).putString("name", out.getString("name"));
                e.putString("hubs", hub + "\n" + String.join("\n", hubs));
                if (!e.commit()) throw new IOException("The phone could not save it.");
                return;
            } catch (Exception x) {
                last = x;
            }
        }
        throw last;
    }

    /** Sends how the phone is, and returns what the hub makes of it. */
    static JSONObject report(Context c) throws Exception {
        JSONObject in = Report.make(c);
        Exception last = new IOException("This phone isn't connected to a labhub.");
        java.util.LinkedHashSet<String> hubs = new java.util.LinkedHashSet<>(java.util.Arrays.asList(get(c, "hubs").split("\n")));
        for (String hub : hubs) {
            if (!hub.startsWith("https://")) continue;
            try {
                JSONObject out = call(hub + "/api/v1/phone/report", get(c, "ca"), get(c, "secret"), in);
                JSONArray more = out.optJSONArray("hubs");
                if (more != null && more.length() > 0) {
                    StringBuilder all = new StringBuilder(hub); // the one that works goes first
                    for (int i = 0; i < more.length(); i++) all.append('\n').append(more.getString(i));
                    set(c, "hubs", all.toString());
                }
                set(c, "last", String.valueOf(System.currentTimeMillis()));
                set(c, "findings", out.optJSONArray("findings") == null ? "[]" : out.getJSONArray("findings").toString());
                set(c, "error", "");
                return out;
            } catch (Removed x) {
                set(c, "error", x.getMessage());
                throw x;
            } catch (Exception x) {
                last = x;
            }
        }
        set(c, "error", last instanceof java.net.SocketTimeoutException || last instanceof java.net.ConnectException || last instanceof java.net.NoRouteToHostException ? "labhub can't be reached from this network." : String.valueOf(last.getMessage()));
        throw last;
    }

    /** An open connection to the hub that works now, for what isn't a report. */
    static HttpsURLConnection connect(Context c, String path) throws Exception {
        HttpsURLConnection u = open(get(c, "hubs").split("\n")[0] + path, factory(get(c, "ca")));
        u.setRequestProperty("Authorization", "Bearer " + get(c, "secret"));
        return u;
    }

    static JSONObject ask(Context c, String path, JSONObject in) throws Exception {
        return call(get(c, "hubs").split("\n")[0] + path, get(c, "ca"), get(c, "secret"), in);
    }

    private static TrustManager[] trust(String pem) throws Exception {
        KeyStore ks = KeyStore.getInstance(KeyStore.getDefaultType());
        ks.load(null);
        ks.setCertificateEntry("hub", CertificateFactory.getInstance("X.509").generateCertificate(new ByteArrayInputStream(pem.getBytes(StandardCharsets.US_ASCII))));
        TrustManagerFactory f = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        f.init(ks);
        return f.getTrustManagers();
    }

    private static JSONObject call(String url, String pem, String secret, JSONObject in) throws Exception {
        HttpsURLConnection u = open(url, factory(pem));
        boolean fine = false;
        u.setReadTimeout(40000); // the hub may take a while to say there is nothing to do
        try {
            if (secret != null) u.setRequestProperty("Authorization", "Bearer " + secret);
            u.setRequestMethod("POST");
            u.setRequestProperty("Content-Type", "application/json");
            u.setDoOutput(true);
            byte[] b = in.toString().getBytes(StandardCharsets.UTF_8);
            u.setFixedLengthStreamingMode(b.length);
            try (OutputStream o = u.getOutputStream()) { o.write(b); }
            int code = u.getResponseCode();
            String text = new String(read(code < 400 ? u.getInputStream() : u.getErrorStream()), StandardCharsets.UTF_8);
            if (code == 401 && secret != null) throw new Removed();
            JSONObject out;
            try { out = new JSONObject(text); } catch (Exception x) { throw new IOException("labhub gave an odd answer (" + code + ")."); }
            fine = true; // the connection can be used again
            if (code >= 400) throw new IOException(out.optString("error", "labhub refused (" + code + ")."));
            return out;
        } finally {
            if (!fine) u.disconnect();
        }
    }

    /** Anyone could answer this: what comes back counts only if its hash is the expected one. Nothing is sent. */
    private static byte[] fetchCA(String hub) throws Exception {
        TrustManager any = new X509TrustManager() {
            @Override public void checkClientTrusted(X509Certificate[] c, String a) { }
            @Override public void checkServerTrusted(X509Certificate[] c, String a) { }
            @Override public X509Certificate[] getAcceptedIssuers() { return new X509Certificate[0]; }
        };
        HttpsURLConnection u = open(hub + "/labhub-ca.crt", sockets(new TrustManager[]{any}));
        u.setHostnameVerifier((h, s) -> true);
        try {
            if (u.getResponseCode() != 200) throw new IOException("That labhub has no certificate of its own.");
            return read(u.getInputStream());
        } finally {
            u.disconnect();
        }
    }

    private static String madeFor = "";
    private static SSLSocketFactory made;

    /** The same one each time, or every request would have to connect anew. */
    private static synchronized SSLSocketFactory factory(String pem) throws Exception {
        if (made == null || !madeFor.equals(pem)) { made = sockets(trust(pem)); madeFor = pem; }
        return made;
    }

    private static SSLSocketFactory sockets(TrustManager[] trust) throws Exception {
        SSLContext tls = SSLContext.getInstance("TLS");
        tls.init(null, trust, new SecureRandom());
        return tls.getSocketFactory();
    }

    private static HttpsURLConnection open(String url, SSLSocketFactory sockets) throws Exception {
        HttpsURLConnection u = (HttpsURLConnection) new URL(url).openConnection();
        u.setSSLSocketFactory(sockets);
        u.setConnectTimeout(6000);
        u.setReadTimeout(20000);
        u.setInstanceFollowRedirects(false);
        return u;
    }

    static byte[] read(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        if (in == null) return new byte[0];
        byte[] b = new byte[8192];
        for (int n; (n = in.read(b)) > 0 && out.size() < 1 << 20; ) out.write(b, 0, n);
        return out.toByteArray();
    }

    private static byte[] der(byte[] pem) throws Exception {
        return CertificateFactory.getInstance("X.509").generateCertificate(new ByteArrayInputStream(pem)).getEncoded();
    }

    private static String hex(byte[] b) {
        StringBuilder s = new StringBuilder();
        for (byte x : b) s.append(String.format("%02x", x));
        return s.toString();
    }
}
