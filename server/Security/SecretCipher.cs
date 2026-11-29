using System.Security.Cryptography;

namespace TaoOps.Server.Security;

/// <summary>
/// 凭据加密助手（B2-4①/B6-1 密文落库口径）：AES-256-GCM。
/// 密钥来源：dataDir/secret.key（32 字节随机，首次自动生成，文件权限收紧到当前用户）。
/// 密文格式：[12B nonce][ciphertext][16B tag]；失败路径零明文——解密失败抛
/// CryptographicException，不回退明文、不打明文日志。
/// </summary>
public static class SecretCipher
{
    private const int NonceSize = 12;
    private const int TagSize = 16;
    private const int KeySize = 32;

    /// <summary>加载或生成密钥文件；返回 32 字节密钥。</summary>
    public static byte[] LoadOrCreateKey(string dataDir)
    {
        Directory.CreateDirectory(dataDir);
        var path = Path.Combine(dataDir, "secret.key");
        if (File.Exists(path))
        {
            var existing = File.ReadAllBytes(path);
            if (existing.Length == KeySize) return existing;
            // 长度异常视为损坏：重生成（旧密文将不可解，属配置损坏而非安全回退）。
            File.Delete(path);
        }
        var key = RandomNumberGenerator.GetBytes(KeySize);
        File.WriteAllBytes(path, key);
        if (OperatingSystem.IsLinux() || OperatingSystem.IsMacOS())
        {
            File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite);
        }
        return key;
    }

    public static byte[] Encrypt(byte[] key, ReadOnlySpan<byte> plaintext)
    {
        var nonce = RandomNumberGenerator.GetBytes(NonceSize);
        var cipher = new byte[plaintext.Length];
        var tag = new byte[TagSize];
        using var gcm = new AesGcm(key, TagSize);
        gcm.Encrypt(nonce, plaintext, cipher, tag);
        var outBytes = new byte[NonceSize + plaintext.Length + TagSize];
        Buffer.BlockCopy(nonce, 0, outBytes, 0, NonceSize);
        Buffer.BlockCopy(cipher, 0, outBytes, NonceSize, plaintext.Length);
        Buffer.BlockCopy(tag, 0, outBytes, NonceSize + plaintext.Length, TagSize);
        return outBytes;
    }

    public static byte[] Decrypt(byte[] key, ReadOnlySpan<byte> blob)
    {
        if (blob.Length < NonceSize + TagSize)
            throw new CryptographicException("密文长度不足，疑似损坏或非本密钥加密。");
        var nonce = blob[..NonceSize].ToArray();
        var tag = blob[^TagSize..].ToArray();
        var cipher = blob[NonceSize..^TagSize];
        var plain = new byte[cipher.Length];
        using var gcm = new AesGcm(key, TagSize);
        gcm.Decrypt(nonce, cipher, tag, plain);
        return plain;
    }

    public static byte[] EncryptString(byte[] key, string plaintext) =>
        Encrypt(key, System.Text.Encoding.UTF8.GetBytes(plaintext));

    public static string DecryptString(byte[] key, byte[] blob) =>
        System.Text.Encoding.UTF8.GetString(Decrypt(key, blob));
}
