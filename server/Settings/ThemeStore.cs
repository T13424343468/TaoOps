using System.IO;
using System.Text.Json;

namespace TaoOps.Server.Settings;

/// <summary>
/// 主题定制存储（FR-B10-3）：JSON 真源（dataDir/theme.json），tmp+move 原子写盘
/// （口径同 SettingsStore）。主题色与暗色模式，dash 设置入口可视化。
/// </summary>
public sealed class ThemeStore
{
    private static readonly JsonSerializerOptions JsonOpts = new() { WriteIndented = true };

    private readonly string _filePath;
    private readonly object _lock = new();

    public ThemeStore(string dataDir)
    {
        Directory.CreateDirectory(dataDir);
        _filePath = Path.Combine(dataDir, "theme.json");
    }

    public string FilePath => _filePath;

    public ThemeSettings Load()
    {
        lock (_lock)
        {
            if (!File.Exists(_filePath)) return new ThemeSettings();
            try
            {
                return JsonSerializer.Deserialize<ThemeSettings>(File.ReadAllText(_filePath), JsonOpts)
                    ?? new ThemeSettings();
            }
            catch (JsonException)
            {
                // 文件损坏（半写/手工误改）时回退默认值，不让面板起不来；下次 Save 覆盖修复。
                return new ThemeSettings();
            }
        }
    }

    public ThemeSettings Save(ThemeSettings settings)
    {
        lock (_lock)
        {
            var tmp = _filePath + ".tmp";
            File.WriteAllText(tmp, JsonSerializer.Serialize(settings, JsonOpts));
            File.Move(tmp, _filePath, overwrite: true);
        }
        return settings;
    }
}

/// <summary>主题设置：主题色（#rrggbb）与暗色模式（FR-B10-3）。</summary>
public sealed class ThemeSettings
{
    /// <summary>主题色，antd colorPrimary；默认 antd 蓝。</summary>
    public string ThemeColor { get; set; } = "#1677ff";
    /// <summary>暗色模式；面板默认暗色（既有口径）。</summary>
    public bool DarkMode { get; set; } = true;
}
