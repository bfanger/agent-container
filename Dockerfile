FROM fedora:45

ENV TZ=Europe/Amsterdam
ENV PATH="/home/assistant/.local/bin:$PATH:/home/assistant/go/bin:/home/assistant/.vite-plus/env:/home/assistant/.local/share/pnpm/bin"
ENV LANG=en_US.UTF-8
ENV LC_ALL=en_US.UTF-8
ENV MOZ_HEADLESS=1
ENV NEXT_TELEMETRY_DISABLED=1

RUN useradd --home /home/assistant --create-home --shell /usr/bin/zsh assistant

RUN dnf update -y && dnf install -y \
  zsh \
  git \
  fd-find \
  ripgrep \
  langpacks-en \
  tmux \
  ImageMagick libheif \
  pngquant \
  ffmpeg \
  neovim \
  chromium firefox libavif libmanette libsecret harfbuzz-icu libwayland-server hyphen enchant2 gstreamer1-plugin-libav libicu libjpeg-turbo \
  jq \
  nmap openssl socat \
  bind-utils \
  procps-ng psmisc tree \
  zip \
  atop btop \
  poppler-utils \
  plocate \
  valkey valkey-compat-redis \
  perl-JSON-PP \
  python3 python3-pip python3-pillow python3-numpy python3-matplotlib python3-scipy python3-pandas python3-requests python3-pyyaml python3-setuptools \
  sdl2-compat-devel SDL2_image-devel SDL2_ttf-devel \
  php php-cli php-fpm php-mysqlnd php-pdo php-gd php-xml php-mbstring php-xdebug php-intl php-redis php-json composer \
  xorg-x11-server-Xvfb xorg-x11-xauth libX11 libXtst java-25-openjdk-devel

RUN npm install -g pnpm yarn
RUN mkdir /app && chown assistant:assistant /app

USER assistant
WORKDIR /home/assistant
COPY --chown=assistant:assistant ./home/assistant/.npmrc /home/assistant/.npmrc

# uv (to allow agents to setup python envs)
RUN curl -LsSf https://astral.sh/uv/install.sh | sh
# Mise (also allow agents to install runtimes not part of the container)
RUN curl -Ls https://mise.run | sh
# Install up to date versions of programming runtimes  
RUN \
  mise use -g golang && \
  mise use -g node && \
  mise use -g bun && \
  mise use -g gh 
# Tooling for Go
RUN mise use -g golangci-lint && mise exec golang -- go install github.com/bokwoon95/wgo@latest 
# Oh My Zsh 
RUN curl -fsSL https://raw.githubusercontent.com/ohmyzsh/ohmyzsh/master/tools/install.sh | sh
RUN git clone https://github.com/zsh-users/zsh-autosuggestions ~/.oh-my-zsh/custom/plugins/zsh-autosuggestions
RUN git clone https://github.com/jessarcher/zsh-artisan.git ~/.oh-my-zsh/custom/plugins/artisan
RUN sed -i "s/plugins=(git)/plugins=(git zsh-autosuggestions composer artisan)/g" ~/.zshrc
RUN pnpm completion zsh >> ~/.zshrc
RUN echo "source ~/.config/.zshrc" >> ~/.zshrc
# Herdr
RUN curl -fsSL https://herdr.dev/install.sh | sh
RUN herdr plugin install lucasleon2107/herdr-tab-title-sync --yes \
  && herdr plugin install rohankewal/herdr-nerd-font-tab-name --yes
# Vite Plus
RUN curl -fsSL https://vite.plus | VP_NODE_MANAGER=no bash
# Claude Code
ENV CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1
RUN curl -fsSL https://claude.ai/install.sh | bash
# Preinstall Playwright & Agent Browser
RUN npx -y playwright install && npm install -g agent-browser  && if [ "$(uname -m)" != "aarch64" ]; then agent-browser install; fi
# LazyVim
COPY --chown=assistant:assistant ./home/assistant/.config/nvim /home/assistant/.config/nvim
RUN /home/assistant/.config/nvim/neovim-docker-postinstall.sh
# OpenCode
RUN npm install -g @opencode/cli
# Pi Agent
COPY --chown=assistant:assistant ./home/assistant/.pi /home/assistant/.pi
RUN npm install -g @earendil-works/pi-coding-agent \
  && pi install npm:pi-agent-browser \
  && pi install git:github.com/liquos/pi-llama-swap
# little-coder
ENV LITTLE_CODER_PERMISSION_MODE="accept-all"
RUN npm install -g little-coder \
  && mkdir -p ~/.config/little-coder/extensions \
  && ln -s ~/.pi/agent/git/github.com/liquos/pi-llama-swap ~/.config/little-coder/extensions/pi-llama-swap
# Herdr integrations
RUN herdr integration install pi \
  && herdr integration install opencode \
  && herdr integration install claude
# Skills
RUN npx -y skills add herdrdev/herdr --skill herdr -g -y
RUN npm install -g rea-agents && rea setup --yes --all-detected && sed -i '/^name:/a disable-model-invocation: true' \
  /home/assistant/.agents/skills/reverse-engineer-anything/SKILL.md \
  /home/assistant/.claude/skills/reverse-engineer-anything/SKILL.md
# MCP preinstall
ENV BLENDER_HOST="host.docker.internal"
RUN uvx mcp-for-blender --help && npx -y chrome-devtools-mcp --help

COPY --chown=assistant:assistant ./home/assistant /home/assistant
# Upgrade agents (when using docker cache is outdated)
RUN claude --update && pi update && /home/assistant/.local/bin/mise up

ENV ZSH_COMPDUMP=/home/assistant/.oh-my-zsh/cache/.zcompdump
RUN zsh -i -c exit 

EXPOSE 80
EXPOSE 3000
EXPOSE 5173
EXPOSE 8000

CMD ["/home/assistant/.config/init.sh"]
