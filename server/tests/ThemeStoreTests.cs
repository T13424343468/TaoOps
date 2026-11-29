using TaoOps.Server.Settings;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>主题定制存储（FR-B10-3）：默认值、落盘回读、原子写盘残留清理、损坏回退。</summary>
public class ThemeStoreTests : IDisposable
{
    private readonly string _dir;
    private readonly ThemeStore _store;

    public ThemeStoreTests()
    {
        _dir = Path.Combine(Path.GetTempPath(), $"taoops-theme-{Guid.NewGuid():N}");
        _store = new ThemeStore(_dir);
    }

    public void Dispose() => Directory.Delete(_dir, recursive: true);

    [Fact]
    public void Load_ReturnsDefaults_WhenFileMissing()
    {
        var s = _store.Load();
        Assert.Equal("#1677ff", s.ThemeColor);
        Assert.True(s.DarkMode);
    }

    [Fact]
    public void Save_PersistsAndRoundTrips()
    {
        _store.Save(new ThemeSettings { ThemeColor = "#00b96b", DarkMode = false });
        Assert.True(File.Exists(_store.FilePath));
        var loaded = _store.Load();
        Assert.Equal("#00b96b", loaded.ThemeColor);
        Assert.False(loaded.DarkMode);
    }

    [Fact]
    public void Save_RemovesTmpFile()
    {
        _store.Save(new ThemeSettings());
        Assert.False(File.Exists(_store.FilePath + ".tmp"));
    }

    [Fact]
    public void Load_ReturnsDefaults_WhenFileCorrupt()
    {
        File.WriteAllText(_store.FilePath, "{ not json");
        var s = _store.Load();
        Assert.Equal("#1677ff", s.ThemeColor);
        Assert.True(s.DarkMode);
    }
}
