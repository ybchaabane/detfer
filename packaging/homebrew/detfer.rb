class Detfer < Formula
  desc "Detached rsync transfers over SSH"
  homepage "https://github.com/ybchaabane/detfer"
  version "0.4.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.4.0/detfer-v0.4.0-darwin-arm64.tar.gz"
      sha256 "3758a62fb94957ea2fddd926ef4c0e4723dc102eead6cb6474d0ab9d24929714"
    end
    on_intel do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.4.0/detfer-v0.4.0-darwin-amd64.tar.gz"
      sha256 "3849cdff50a913ca845f2d5451e91eef5f5be0b9f404fb6719aa219a2e3ecbe1"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.4.0/detfer-v0.4.0-linux-arm64.tar.gz"
      sha256 "68a0b2da5e412211761e74af85beaddbdef3a47a2eed7b4632bac938e70675b8"
    end
    on_intel do
      url "https://github.com/ybchaabane/detfer/releases/download/v0.4.0/detfer-v0.4.0-linux-amd64.tar.gz"
      sha256 "65797cfbeee2f050d0d3fcf170f26e3ec0b120005408f80cce4419d6b36344f4"
    end
  end

  depends_on "openssh"
  depends_on "rsync" if OS.linux?

  def install
    bin.install "detfer"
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
