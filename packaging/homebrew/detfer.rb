class Detfer < Formula
  desc "Detached rsync transfers over SSH"
  homepage "https://github.com/ybchaabane/detfer"
  version "0.3.1"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.3.1/detfer-v0.3.1-darwin-arm64.tar.gz"
      sha256 "f5f49674921bb62b16b620fd3e88285aa4a59cca994768a79916246df17b1710"
    end
    on_intel do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.3.1/detfer-v0.3.1-darwin-amd64.tar.gz"
      sha256 "28615aebc4a9c5d87ecfff8bb54eb860c292de76afe1d447fbd8715b0f5a3e8a"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.3.1/detfer-v0.3.1-linux-arm64.tar.gz"
      sha256 "251ddb26062b26cd815c7b4bcbc03fa777fa8808df2e82ce5d8401ed32b06918"
    end
    on_intel do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.3.1/detfer-v0.3.1-linux-amd64.tar.gz"
      sha256 "63b9f4ce10c65f781cb2f9fc52efa3f439521890bc0d934e91e41383e50ccf95"
    end
  end

  depends_on "openssh"
  depends_on "rsync" if OS.linux?

  def install
    bin.install "detfer"
    # v0.3.1 archives predate the completion command.
    generate_completions_from_executable(bin/"detfer", "completion") if quiet_system(bin/"detfer", "completion", "bash")
  end

  def caveats
    <<~EOS
      The Homebrew formula installs a controller binary. Executors still need a
      Linux detfer runtime; download the matching Linux archive and pass it to
      setup --binary.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/detfer version")
  end
end
