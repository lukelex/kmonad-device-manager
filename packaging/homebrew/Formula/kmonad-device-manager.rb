class KmonadDeviceManager < Formula
  desc "Supervise validated KMonad keyboard configurations"
  homepage "https://github.com/lukelex/kmonad-device-manager"
  head "https://github.com/lukelex/kmonad-device-manager.git", branch: "ci/desktop-shared-supervision"

  depends_on "go" => :build
  depends_on :macos

  def install
    ENV["CGO_ENABLED"] = "1"
    system "go", "build", *std_go_args(ldflags: "-s -w"), "./cmd/kmonad-device-manager"
    man1.install "docs/kmonad-device-manager.1"
    doc.install "docs/desktop-setup.md"
  end

  test do
    assert_match "kmonad-device-manager", shell_output("#{bin}/kmonad-device-manager --version --json")
  end
end
