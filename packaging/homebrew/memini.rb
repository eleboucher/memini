# frozen_string_literal: true

# Not published anywhere. To use it, copy this file to Formula/memini.rb in a
# tap repository (a repository named homebrew-<name>) and replace the version
# and the four sha256 values with those from memini_<version>_checksums.txt of
# that release. The zero checksums below are placeholders: brew refuses them.
# See docs/operations/distribution.md.
class Memini < Formula
  desc "Memory service for AI agents over MCP and REST"
  homepage "https://git.erwanleboucher.dev/eleboucher/memini"
  version "0.7.41"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "https://git.erwanleboucher.dev/eleboucher/memini/releases/download/v#{version}/memini_#{version}_darwin_arm64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://git.erwanleboucher.dev/eleboucher/memini/releases/download/v#{version}/memini_#{version}_darwin_amd64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  on_linux do
    on_arm do
      url "https://git.erwanleboucher.dev/eleboucher/memini/releases/download/v#{version}/memini_#{version}_linux_arm64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://git.erwanleboucher.dev/eleboucher/memini/releases/download/v#{version}/memini_#{version}_linux_amd64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  def install
    bin.install "memini"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/memini version")
  end
end
