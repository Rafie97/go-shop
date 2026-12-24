{ lib, buildGoModule }:

# The one package definition, used by flake.nix (packages, devShell) and by
# nix/module.nix as its default package.
buildGoModule {
  pname = "go-shop";
  version = "0.1.0";

  src = lib.cleanSource ./..;

  # vendor/ is committed, so no vendor hash is needed.
  vendorHash = null;

  # Static binary (no cgo), so the output also runs in a plain Alpine image.
  env.CGO_ENABLED = "0";

  # templ is pinned through go.mod and vendored (internal/tools/tools.go), so
  # the generator always matches the vendored templ runtime. nixpkgs' templ
  # may be a different version and must not be used here.
  preBuild = ''
    go run github.com/a-h/templ/cmd/templ generate
  '';

  subPackages = [ "cmd/server" ];

  ldflags = [ "-s" "-w" ];

  postInstall = ''
    mkdir -p $out/share/go-shop
    cp -r static $out/share/go-shop/
    cp -r db $out/share/go-shop/
  '';

  meta = with lib; {
    description = "Self-hosted grocery store shopping assistant";
    homepage = "https://github.com/Rafie97/go-shop";
    license = licenses.mit;
    mainProgram = "server";
  };
}
