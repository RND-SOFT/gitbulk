ARG BASE_TAG=alpine
ARG BASE_IMG=library/ruby
ARG BUILDKIT_INLINE_CACHE=1

FROM ${BASE_IMG}:${BASE_TAG}
ARG BUILDKIT_INLINE_CACHE=1

WORKDIR /home/app

RUN mkdir -p /usr/local/etc \
  && { \
    echo 'install: --no-document'; \
    echo 'update: --no-document'; \
  } >> /usr/local/etc/gemrc \
  && echo 'gem: --no-document' > ~/.gemrc

RUN set -ex \
  && curl -L https://github.com/docker/compose/releases/download/1.20.0/docker-compose-`uname -s`-`uname -m` -o /usr/local/bin/docker-compose \
  && chmod +x /usr/local/bin/docker-compose \
  && cp -f /usr/local/bin/docker-compose /usr/bin/docker-compose

#RUN set -ex \
#  && apk add --no-cache build-base git curl

ADD Gemfile Gemfile.lock *.gemspec /home/app/
ADD lib/gitbulk/version.rb /home/app/lib/gitbulk/

RUN set -ex \
  && gem install bundler && gem update bundler \
  && bundle install --jobs=3 \
  && gem cleanup  \
  && rm -rf /tmp/* /var/tmp/* /usr/src/ruby /root/.gem /usr/local/bundle/cache

ONBUILD ADD . /home/app/

ONBUILD RUN set -ex \
  && bundle install --jobs=3 \
  && gem cleanup  \
  && rm -rf /tmp/* /var/tmp/* /usr/src/ruby /root/.gem /usr/local/bundle/cache

CMD ["tail", "-f", "/dev/null"]


