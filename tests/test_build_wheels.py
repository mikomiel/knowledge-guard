"""The wheels of a release: what PyPI, the installer and the release check read."""

import base64
import hashlib
import re
import sys
import zipfile
from email import message_from_string
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parents[1] / "scripts"))
import build_wheels  # noqa: E402

PLATFORM = "manylinux_2_17_x86_64.musllinux_1_2_x86_64"
README = "See [the settings](docs/configuration.md#accounts), [here](#here) and [there](https://example.com/a)."


def made(out: Path, epoch: int = 1_800_000_000, platform: str = PLATFORM) -> Path:
    licenses = {"LICENSE": b"text", "third_party/go/LICENSE": b"more text"}
    return build_wheels.wheel(out, "1.2.3", platform, b"program", licenses, README, epoch)


def test_the_release_check_reads_the_name_of_every_wheel():
    # The pattern of ExactMerge's release-finalize: project, version and three tags.
    pattern = re.compile(r"([^-]+)-([^-]+)(?:-[^-]+)?(?:-[^-]+){3}\.whl")
    for platform in build_wheels.PLATFORMS.values():
        match = pattern.fullmatch(f"lorecite-1.2.3-py3-none-{platform}.whl")
        assert match and match[1] == "lorecite" and match[2] == "1.2.3"


def test_a_wheel_holds_the_program_its_licenses_and_true_hashes(tmp_path: Path):
    with zipfile.ZipFile(made(tmp_path)) as archive:
        program = archive.getinfo("lorecite-1.2.3.data/scripts/lorecite")
        assert program.external_attr >> 16 == 0o100755
        info = "lorecite-1.2.3.dist-info"
        assert archive.read(f"{info}/licenses/third_party/go/LICENSE") == b"more text"
        assert "Tag: py3-none-musllinux_1_2_x86_64" in archive.read(f"{info}/WHEEL").decode()
        record = archive.read(f"{info}/RECORD").decode().splitlines()
        assert [line.split(",")[0] for line in record] == archive.namelist()
        for line in record[:-1]:
            name, digest, size = line.split(",")
            content = archive.read(name)
            expected = base64.urlsafe_b64encode(hashlib.sha256(content).digest()).rstrip(b"=")
            assert digest == f"sha256={expected.decode()}"
            assert int(size) == len(content)


def test_each_license_entry_names_a_file_in_the_licenses_folder(tmp_path: Path):
    # PEP 639: the entry is relative to the project root, so it has no "licenses/" prefix.
    info = "lorecite-1.2.3.dist-info"
    with zipfile.ZipFile(made(tmp_path)) as archive:
        metadata = archive.read(f"{info}/METADATA").decode()
        stored = [name for name in archive.namelist() if name.startswith(f"{info}/licenses/")]
    entries = re.findall("^License-File: (.+)$", metadata, re.M)
    assert entries == ["LICENSE", "third_party/go/LICENSE"]
    assert stored == [f"{info}/licenses/{entry}" for entry in entries]


def test_windows_gets_its_tag_and_a_program_that_it_can_start(tmp_path: Path):
    script = "lorecite-1.2.3.data/scripts/lorecite"
    # An installer asks for the tag of sysconfig.get_platform(): win-amd64 or win-arm64.
    windows = {"amd64": "win_amd64", "arm64": "win_arm64"}
    for (system, arch), platform in build_wheels.PLATFORMS.items():
        with zipfile.ZipFile(made(tmp_path, platform=platform)) as archive:
            names = archive.namelist()
            tags = archive.read("lorecite-1.2.3.dist-info/WHEEL").decode()
        if system == "windows":
            assert names[0] == f"{script}.exe"
            assert re.findall("^Tag: (.+)$", tags, re.M) == [f"py3-none-{windows.pop(arch)}"]
        else:
            assert names[0] == script
    assert not windows  # Both were built.


def test_one_input_gives_one_file(tmp_path: Path):
    for folder in ("first", "second"):
        (tmp_path / folder).mkdir()
    first, second = made(tmp_path / "first"), made(tmp_path / "second")
    assert first.read_bytes() == second.read_bytes()


def test_links_in_the_description_lead_to_the_release(tmp_path: Path):
    with zipfile.ZipFile(made(tmp_path)) as archive:
        metadata = archive.read("lorecite-1.2.3.dist-info/METADATA").decode()
    assert f"{build_wheels.SOURCE}/blob/v1.2.3/docs/configuration.md#accounts)" in metadata
    assert metadata.startswith("Metadata-Version: 2.4\nName: lorecite\nVersion: 1.2.3\n")
    assert "[here](#here)" in metadata
    assert "[there](https://example.com/a)" in metadata


def test_pypi_gets_the_fields_that_a_visitor_reads(tmp_path: Path):
    with zipfile.ZipFile(made(tmp_path)) as archive:
        metadata = archive.read("lorecite-1.2.3.dist-info/METADATA").decode()
    fields = message_from_string(metadata)
    assert len(fields["Summary"]) <= 512  # The limit of PyPI.
    assert "mcp" in fields["Keywords"].split(",")
    assert fields.get_all("Classifier") == list(build_wheels.CLASSIFIERS)
    urls = dict(entry.split(", ") for entry in fields.get_all("Project-URL"))
    assert urls == {
        "Documentation": f"{build_wheels.SOURCE}/tree/v1.2.3/docs",
        "Repository": build_wheels.SOURCE,
        "Issues": f"{build_wheels.SOURCE}/issues",
        "Changelog": f"{build_wheels.SOURCE}/blob/v1.2.3/CHANGELOG.md",
    }


def test_the_readme_keeps_the_marker_of_the_mcp_registry():
    # The registry looks for it in the description on PyPI, which a release cannot change later:
    # https://modelcontextprotocol.io/registry/package-types
    readme = (build_wheels.ROOT / "README.md").read_text(encoding="utf-8")
    marker = "<!-- mcp-name: io.github.mikomiel/lorecite -->"
    assert marker in build_wheels.description(readme, "1.2.3").splitlines()


def test_libc_comes_with_the_license_of_tre(tmp_path: Path):
    (tmp_path / "LICENSE").write_bytes(b"license of libc")
    licenses = build_wheels.collect_licenses({"modernc.org/libc": tmp_path})
    assert licenses["third_party/modernc.org/libc/LICENSE"] == b"license of libc"
    text = licenses["third_party/modernc.org/libc/TRE.txt"].decode()
    assert "Ville Laurikari" in text
    assert "2. Redistributions in binary form must reproduce" in text
