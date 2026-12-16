{pkgs, ...}: {
  languages.go.enable = true;

  packages = with pkgs; [
    alejandra
    golangci-lint
  ];

  git-hooks.hooks = {
    alejandra.enable = true;
    gofmt.enable = true;
    golangci-lint.enable = true;
  };
}
