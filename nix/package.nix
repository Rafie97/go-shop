{ lib
, buildGoModule
, templ
, fetchFromGitHub
}:

buildGoModule rec {
  pname = "go-shop";
  version = "0.1.0";

  src = ./..;

  vendorHash = null; # Set this after running `go mod vendor`

  nativeBuildInputs = [ templ ];

  preBuild = ''
    templ generate
  '';

  subPackages = [ "cmd/server" ];

  postInstall = ''
    mkdir -p $out/share/go-shop
    cp -r static $out/share/go-shop/
    cp -r db $out/share/go-shop/
  '';

  ldflags = [
    "-s"
    "-w"
    "-X main.version=${version}"
  ];

  meta = with lib; {
    description = "Self-hosted grocery store shopping assistant";
    homepage = "https://github.com/rafa/go-shop";
    license = licenses.mit;
    maintainers = [ ];
    mainProgram = "server";
  };
}
